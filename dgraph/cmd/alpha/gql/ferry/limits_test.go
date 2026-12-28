//go:build gql_experiment

/*
 * SPDX-License-Identifier: Apache-2.0
 */

package ferry

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/metadata"

	"github.com/dgraph-io/dgo/v250/protos/api"
	"github.com/dgraph-io/dgraph/v25/dgraphapi"
	"github.com/dgraph-io/dgraph/v25/edgraph"
	"github.com/dgraph-io/dgraph/v25/worker"
)

// Count labels on system nodes too. A new tenant already contains accounts and groups.
// Count raw links separately so an empty filtered result cannot hide excess work.
func ferryFixtureCounts(t *testing.T, ctx context.Context, db api.DgraphClient) (memberships, passengers, links int) {
	t.Helper()
	resp, err := db.Query(ctx, &api.Request{ReadOnly: true, Query: `{
        nodes(func: has(dgraph.type)) { labels: dgraph.type }
        sources(func: has(booked)) { n: count(booked) }
    }`})
	require.NoError(t, err)
	var data struct {
		Nodes   []struct{ Labels []string }
		Sources []struct{ N int }
	}
	require.True(t, json.Unmarshal(resp.Json, &data) == nil && data.Nodes != nil && data.Sources != nil)
	for _, node := range data.Nodes {
		require.NotEmpty(t, node.Labels)
		for _, label := range node.Labels {
			memberships++
			if label == "Passenger" {
				passengers++
			}
		}
	}
	for _, source := range data.Sources {
		links += source.N
	}
	return
}

type ferryLimitCase struct {
	name, refusal                  string
	passengers, links, memberships int
	portsOnly                      bool
}

func (tc ferryLimitCase) graph(system int) []byte {
	var graph strings.Builder
	for i := range tc.passengers {
		fmt.Fprintf(&graph, "_:P%d <dgraph.type> \"Passenger\" .\n", i)
	}
	targets := 500
	if tc.portsOnly {
		// A single high-degree source points only to ports, never to a sailing.
		targets = tc.links
		for i := range targets {
			fmt.Fprintf(&graph, "_:Port%d <dgraph.type> \"Port\" .\n_:P0 <booked> _:Port%d .\n", i, i)
		}
	} else {
		for i := range targets {
			fmt.Fprintf(&graph, "_:F%d <dgraph.type> \"Sailing\" .\n", i)
		}
		for i := range tc.links {
			fmt.Fprintf(&graph, "_:P%d <booked> _:F%d .\n", i, i/2)
		}
	}
	// Unbooked sailings grow the type index without changing the ticket list.
	for i := system + tc.passengers + targets; i < tc.memberships; i++ {
		fmt.Fprintf(&graph, "_:Unused%d <dgraph.type> \"Sailing\" .\n", i)
	}
	return []byte(graph.String())
}

func (tc ferryLimitCase) manifest(t *testing.T, uids map[string]string) map[string][]string {
	t.Helper()
	want := make(map[string][]string)
	for i := range tc.passengers {
		passenger := uids[fmt.Sprintf("P%d", i)]
		require.True(t, passenger != "")
		want[passenger] = nil
		if !tc.portsOnly && i < tc.links {
			target := uids[fmt.Sprintf("F%d", i/2)]
			require.True(t, target != "")
			want[passenger] = []string{target}
		}
	}
	return want
}

func ferryZeroListening() bool {
	c, err := net.DialTimeout("tcp", "127.0.0.1:5080", time.Second)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

// checkFerryLimits tests a full ticket desk. Two passengers book each of 500 sailings.
// Expect all 1,000 tickets, including while Zero is down. One extra type membership,
// passenger or unfiltered link must keep the route closed instead of losing tickets.
func checkFerryLimits(t *testing.T, root *dgraphapi.HTTPClient, db api.DgraphClient,
	active *atomic.Pointer[ferrySnapshot], stopZero, startZero func()) {
	t.Helper()
	active.Store(nil)
	for _, tc := range []ferryLimitCase{
		{"at capacity", "", 1000, 1000, 4096, false},
		{"one more label", "memberships", 1000, 1000, 4097, false},
		{"one more passenger", "sources", 1001, 1000, 4096, false},
		{"all links filtered", "links", 1, 1001, 4096, true},
	} {
		ok := t.Run(tc.name, func(t *testing.T) {
			defer active.Store(nil)
			ctx, cancel := context.WithTimeout(t.Context(), 75*time.Second)
			defer cancel()
			ns, err := root.AddNamespace()
			require.NoError(t, err)
			require.Positive(t, ns)
			admin := httpUser(t, dgraphapi.DefaultUser, dgraphapi.DefaultPassword, ns)
			desk := clerk(t, admin, ns, "desk", "dgraph.type", "booked")
			ctx = metadata.AppendToOutgoingContext(ctx, "accessJwt", admin.AccessJwt)
			_, err = db.Alter(ctx, &api.Operation{Schema: "booked: [uid] ."})
			require.NoError(t, err)
			require.Eventually(t, func() bool { return worker.AclCachePtr.CanReadGQL(ns, []string{"desk-readers"}, "booked") },
				10*time.Second, 100*time.Millisecond)
			system, passengers, links := ferryFixtureCounts(t, ctx, db)
			require.Positive(t, system)
			require.Zero(t, passengers)
			require.Zero(t, links)

			write, err := db.Query(ctx, &api.Request{CommitNow: true,
				Mutations: []*api.Mutation{{SetNquads: tc.graph(system)}},
			})
			require.NoError(t, err)
			memberships, passengers, links := ferryFixtureCounts(t, ctx, db)
			require.Equal(t, tc.memberships, memberships)
			require.Equal(t, tc.passengers, passengers)
			require.Equal(t, tc.links, links)
			want := tc.manifest(t, write.Uids)
			commit := write.GetTxn().GetCommitTs()
			s, why := prepareFerry(ctx, db, ns, commit, want, "desk")
			require.Equal(t, tc.refusal, why)
			if tc.refusal != "" {
				require.True(t, s == nil)
				postFerry(t, desk, deskQuery, 503)
				return
			}
			active.Store(s)
			tickets := func() {
				t.Helper()
				var table ferryTable
				require.True(t, json.Unmarshal(postFerry(t, desk, deskQuery, 200), &table) == nil)
				require.Equal(t, []string{"s"}, table.Columns)
				require.Equal(t, 1000, len(table.Rows))
				counts := make(map[string]int)
				for _, row := range table.Rows {
					counts[row[0]]++
				}
				require.Equal(t, 500, len(counts))
				for i := range 500 {
					require.Equal(t, 2, counts[write.Uids[fmt.Sprintf("F%d", i)]])
				}
			}
			require.True(t, ferryZeroListening())
			tickets()
			checkFerryCancellation(t, s, desk)
			checkStalledUpload(t, s, desk)
			checkBlockedIO(t, s, desk)
			require.Zero(t, edgraph.GQLPendingQueries())
			func() {
				stopZero()
				defer startZero()
				defer active.Store(nil)
				require.False(t, ferryZeroListening())
				checkFerryCancellation(t, s, desk)
				checkStalledUpload(t, s, desk)
				checkBlockedIO(t, s, desk)
				tickets()
				require.False(t, ferryZeroListening())

				// End this run and try a new setup with no leader. Its
				// caller can give up before the engine's timestamp wait
				// ends. Discard the failed setup and keep the route off.
				active.Store(nil)
				unavailable, stop := context.WithTimeout(ctx, 500*time.Millisecond)
				defer stop()
				closed, reason := prepareFerry(unavailable, db, ns, commit, want, "desk")
				require.True(t, closed == nil && reason == "snapshot", reason)
				postFerry(t, desk, deskQuery, 503)
			}()
			require.Eventually(t, ferryZeroListening, 20*time.Second, 100*time.Millisecond)
			postFerry(t, desk, deskQuery, 503)
			// The client timeout cannot release a server-side timestamp
			// wait. Do not reopen while any admission slot is still held.
			require.Eventually(t, func() bool { return edgraph.GQLPendingQueries() == 0 },
				20*time.Second, 100*time.Millisecond, "previous setup is still running")
			fresh, why := prepareFerry(ctx, db, ns, commit, want, "desk")
			require.Empty(t, why)
			active.Store(fresh)
			tickets()
			t.Log("All 1,000 tickets verified before, during and after the Zero outage")
		})
		if !ok {
			t.FailNow()
		}
	}
}
