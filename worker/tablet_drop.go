/*
 * SPDX-FileCopyrightText: © 2017-2026 Istari Digital, Inc.
 * SPDX-License-Identifier: Apache-2.0
 */

package worker

import (
	"context"
	"fmt"
	"time"

	"github.com/dgraph-io/dgraph/v25/posting"
	"github.com/dgraph-io/dgraph/v25/protos/pb"
	"github.com/dgraph-io/dgraph/v25/tok/hnsw"
	"github.com/dgraph-io/ristretto/v2/z"
	"github.com/pkg/errors"
	"go.etcd.io/etcd/raft/v3/raftpb"
	"google.golang.org/protobuf/proto"
)

func matchesTabletDrop(drop *pb.TabletDrop, pred string) bool {
	return drop != nil && (drop.All || drop.Predicate == pred ||
		pred == drop.Predicate+hnsw.VecEntry || pred == drop.Predicate+hnsw.VecKeyword ||
		pred == drop.Predicate+hnsw.VecDead)
}

// Only ordinary full/predicate drops need to retire tablet registrations.
// DROP_DATA, DROP_TYPE and embedded mode retain their existing paths.
func tabletDropRequest(m *pb.Mutations) *pb.TabletDrop {
	if m.DropOp == pb.Mutations_ALL {
		return &pb.TabletDrop{All: true, StartTs: m.StartTs}
	}
	if len(m.Edges) == 1 && len(m.Schema) == 0 && len(m.Types) == 0 &&
		m.Edges[0].Op == pb.DirectedEdge_DEL && isDeletePredicateEdge(m.Edges[0]) {
		return &pb.TabletDrop{Predicate: m.Edges[0].Attr, StartTs: m.StartTs}
	}
	return nil
}

func dropTabletOverNetwork(ctx context.Context, req *pb.TabletDrop) error {
	pl := groups().connToZeroLeader()
	if pl == nil {
		return errNoConnection
	}
	if _, err := pb.NewZeroClient(pl.Get()).DropTablet(ctx, req); err != nil {
		return err
	}
	// The next mutation must not route using a cached assignment that Zero
	// has removed. Refresh even if the membership stream is behind.
	return UpdateMembershipState(ctx)
}

// Tablet drops are coordinated by Zero. Validate the token against its
// committed membership before allowing an Alpha Raft drop proposal. The
// Raft fence and seal are separate, deterministic proposals so that pending
// transactions can be aborted and the destructive operation retried.
func (w *grpcWorker) applyTabletDrop(ctx context.Context, m *pb.Mutations) error {
	n := groups().Node
	fence := m.TabletDropFence
	if n.tabletDropSealed.Load() >= fence {
		return nil
	}
	if err := UpdateMembershipState(ctx); err != nil {
		return err
	}
	state := GetMembershipState()
	pending := state.TabletDrop
	want := tabletDropRequest(m)
	if pending == nil || want == nil || pending.Fence != fence ||
		pending.All != want.All || pending.Predicate != want.Predicate ||
		pending.StartTs != want.StartTs {
		return errors.New("tablet drop token no longer active")
	}
	if err := n.proposeAndWait(ctx, &pb.Proposal{TabletDropFence: fence}); err != nil {
		return err
	}
	if err := posting.Oracle().WaitForTs(ctx, m.StartTs); err != nil {
		return err
	}
	if err := n.proposeAndWait(ctx, &pb.Proposal{Mutations: m}); err != nil {
		return err
	}
	return n.proposeAndWait(ctx, &pb.Proposal{TabletDropSeal: fence})
}

// tabletDropAt reconstructs the deterministic barrier state for a specified
// Raft index, starting at the previous snapshot. Checkpoint replay can skip
// already-applied entries, so restoring the markers from the log is necessary
// even when their destructive work does not need to be replayed.
func (n *node) tabletDropAt(index uint64) (fence, seal uint64, err error) {
	snap, err := n.Store.Snapshot()
	if err != nil {
		return 0, 0, err
	}
	state := &pb.Snapshot{}
	if len(snap.Data) > 0 {
		if err := proto.Unmarshal(snap.Data, state); err != nil {
			return 0, 0, err
		}
	}
	fence, seal = state.TabletDropFence, state.TabletDropSealed
	if index <= snap.Metadata.Index {
		return fence, seal, nil
	}
	first, err := n.Store.FirstIndex()
	if err != nil {
		return 0, 0, err
	}
	if snap.Metadata.Index > 0 && first != snap.Metadata.Index+1 {
		return 0, 0, errors.New("snapshot advanced while reading tablet drop markers")
	}
	for i := first; i <= index; {
		entries, err := n.Store.Entries(i, index+1, 16<<20)
		if err != nil {
			return 0, 0, err
		}
		if len(entries) == 0 {
			return 0, 0, fmt.Errorf("missing Raft entries while reading tablet drop markers at %d", i)
		}
		for _, entry := range entries {
			if entry.Type != raftpb.EntryNormal || len(entry.Data) == 0 {
				continue
			}
			var proposal pb.Proposal
			if err := proto.Unmarshal(entry.Data[8:], &proposal); err != nil {
				return 0, 0, err
			}
			fence = max(fence, proposal.TabletDropFence)
			seal = max(seal, proposal.TabletDropSeal)
		}
		i = entries[len(entries)-1].Index + 1
	}
	return fence, seal, nil
}

// The Raft apply loop serializes drops. Keep rollups from writing data read
// before DropPrefix, including on followers. Finish synchronously removes
// this operation's marker so a rapid subsequent drop cannot lose its guard.
func (n *node) pauseRollupForTabletDrop() func() {
	n.opsLock.Lock()
	if rollup, ok := n.ops[opRollup]; ok {
		delete(n.ops, opRollup)
		rollup.SignalAndWait()
	}
	closer := z.NewCloser(1)
	n.ops[opTabletDrop] = operation{Closer: closer}
	n.opsLock.Unlock()
	return func() {
		closer.Done()
		n.opsLock.Lock()
		if current := n.ops[opTabletDrop]; current.Closer == closer {
			delete(n.ops, opTabletDrop)
		}
		n.opsLock.Unlock()
		if n.tabletDropRollupScheduled.CompareAndSwap(false, true) {
			go func() {
				select {
				case <-n.closer.HasBeenClosed():
					n.tabletDropRollupScheduled.Store(false)
				case <-time.After(10 * time.Second):
					n.tabletDropRollupScheduled.Store(false)
					_, _ = n.startTask(opRollup)
				}
			}()
		}
	}
}
