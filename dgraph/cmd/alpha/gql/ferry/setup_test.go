//go:build gql_experiment

/*
 * SPDX-License-Identifier: Apache-2.0
 */

package ferry

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/dgraph-io/badger/v4"
	"github.com/dgraph-io/dgo/v250/protos/api"
	"github.com/dgraph-io/dgraph/v25/gql"
	"github.com/dgraph-io/dgraph/v25/posting"
	"github.com/dgraph-io/dgraph/v25/worker"
	"github.com/dgraph-io/dgraph/v25/x"
)

// A disk read of unsummarized changes can enqueue work that requests a
// timestamp. Let the normal rollup process finish before taking the snapshot.
// No data or schema writers are allowed during setup or while serving.
func settled(ctx context.Context, ns, ts uint64, link string) bool {
	txn := worker.State.Pstore.NewTransactionAt(ts, false)
	defer txn.Discard()
	opts := badger.DefaultIteratorOptions
	opts.PrefetchValues = false
	it := txn.NewIterator(opts)
	defer it.Close()
	ready := true
	for _, pred := range []string{"dgraph.type", link} {
		prefix := x.PredicatePrefix(x.NamespaceAttr(ns, pred))
		it.Seek(prefix)
		for ; it.ValidForPrefix(prefix); it.Next() {
			if ctx.Err() != nil {
				return false
			}
			switch it.Item().UserMeta() {
			case posting.BitCompletePosting, posting.BitEmptyPosting:
			case posting.BitDeltaPosting:
				ready = false
				if ts == math.MaxUint64 {
					// Reading each pending list also schedules low-priority
					// batches which the engine may have dropped under load.
					key := it.Item().KeyCopy(nil)
					versions := badger.DefaultIteratorOptions
					versions.AllVersions = true
					versions.PrefetchValues = false
					all := txn.NewIterator(versions)
					all.Seek(key)
					_, err := posting.ReadPostingList(key, all)
					all.Close()
					if err != nil {
						return false
					}
				}
			default:
				return false
			}
		}
	}
	return ready
}

func inventoryQuery(m gql.Mapping) string {
	if m.Selection() == "" {
		return ""
	}
	return fmt.Sprintf(`{
    labels(func: has(dgraph.type)) { labels: dgraph.type }
    links(func: has(%s)) { booked: %s { uid } }
    %s
}`, m.Predicate, m.Predicate, m.Selection())
}

// Open only on a verified, ordinary read after the final fixture commit.
// The operator's manifest comes from the loader's UID assignments and
// hand-written expected pairs, independently of the inventory query.
func prepareFerry(ctx context.Context, client api.DgraphClient, ns, commit uint64,
	expected map[string][]string, disclose ...string) (*ferrySnapshot, string) {
	return prepareMappedRead(ctx, client, ns, commit, gql.BookingMapping(), expected, disclose...)
}

func prepareMappedRead(ctx context.Context, client api.DgraphClient, ns, commit uint64, m gql.Mapping,
	expected map[string][]string, disclose ...string) (*ferrySnapshot, string) {
	if commit == 0 {
		return nil, "mapping"
	}
	// A commit reply can precede local application. Wait for the final
	// fixture write before checking which posting lists need a rollup.
	if posting.Oracle().WaitForTs(ctx, commit) != nil {
		return nil, "settling"
	}
	if !ferrySchema(ctx, ns, m) {
		return nil, "mapping"
	}
	for !settled(ctx, ns, math.MaxUint64, m.Predicate) {
		select {
		case <-ctx.Done():
			return nil, "settling"
		case <-time.After(100 * time.Millisecond):
		}
	}
	resp, err := client.Query(ctx, &api.Request{Query: inventoryQuery(m), ReadOnly: true})
	if err != nil || ctx.Err() != nil || resp.GetTxn().GetStartTs() < commit || resp.GetTxn().GetHash() == "" {
		return nil, "snapshot"
	}
	ts := resp.Txn.StartTs
	if !settled(ctx, ns, ts, m.Predicate) || !ferrySchema(ctx, ns, m) {
		return nil, "mapping"
	}
	var data struct {
		Labels     []struct{ Labels []string }
		Links      []struct{ Booked []struct{ UID string } }
		Passengers json.RawMessage
	}
	if json.Unmarshal(resp.Json, &data) != nil || data.Labels == nil || data.Links == nil {
		return nil, "inventory"
	}
	memberships, links := 0, 0
	for _, n := range data.Labels {
		if len(n.Labels) == 0 {
			return nil, "inventory"
		}
		memberships += len(n.Labels)
	}
	for _, n := range data.Links {
		if len(n.Booked) == 0 {
			return nil, "inventory"
		}
		links += len(n.Booked)
	}
	if memberships > ferryTypes {
		return nil, "memberships"
	}
	if links > ferryLinks {
		return nil, "links"
	}
	if len(expected) > ferrySources {
		return nil, "sources"
	}
	s := &ferrySnapshot{ns: ns, mapping: m, ts: ts, hash: resp.Txn.Hash, slot: make(chan struct{}, 1),
		manifest: make(map[string][]string), disclose: make(map[string]bool)}
	for id, children := range expected {
		if id == "" || slices.Contains(children, "") {
			return nil, "manifest"
		}
		s.manifest[id] = slices.Clone(children)
		slices.Sort(s.manifest[id])
		if len(slices.Compact(s.manifest[id])) != len(children) {
			return nil, "parallel"
		}
	}
	for _, user := range disclose {
		s.disclose[user] = true
	}
	raw := append([]byte(`{"passengers":`), data.Passengers...)
	if s.project(ctx, append(raw, '}'), ferryStatement{target: "s"}) == nil {
		return nil, "manifest"
	}
	return s, ""
}

// A controlled setup failure must not leave a usable timestamp behind. This
// stand-in is only used with the route off, never to answer a GQL request.
type unavailableSetup struct {
	api.DgraphClient
	delay  bool
	called bool
}

func (f *unavailableSetup) Query(ctx context.Context, req *api.Request, _ ...grpc.CallOption) (*api.Response, error) {
	f.called = req.ReadOnly && !req.BestEffort && req.StartTs == 0
	if f.delay {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return nil, status.Error(codes.Unavailable, "no Zero leader")
}

// checkUnavailableSetup tests a stalled timestamp and a missing leader.
// The desk must remain closed in both cases so a clerk cannot print stale tickets.
func checkUnavailableSetup(t *testing.T, token string, commit uint64, want map[string][]string) {
	t.Helper()
	for _, delay := range []bool{true, false} {
		client := &unavailableSetup{delay: delay}
		ctx, cancel := context.WithTimeout(t.Context(), 150*time.Millisecond)
		s, why := prepareFerry(ctx, client, 0, commit, want, "desk")
		cancel()
		require.True(t, client.called && s == nil && why == "snapshot")
		postFerry(t, token, deskQuery, 503)
	}
}

// TestFerrySetupCancellation tests an interrupted wait for the last booking.
// The clerk must never get a snapshot that omits a just-confirmed ticket.
// Setup should stop before inspecting the schema or querying the inventory.
func TestFerrySetupCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	pending := posting.Oracle().MaxAssigned() + 1
	snapshot, why := prepareMappedRead(ctx, nil, 0, pending, gql.Mapping{}, nil)
	require.Nil(t, snapshot)
	require.Equal(t, "settling", why)
}
