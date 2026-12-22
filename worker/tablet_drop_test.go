/*
 * SPDX-FileCopyrightText: © 2017-2026 Istari Digital, Inc.
 * SPDX-License-Identifier: Apache-2.0
 */

package worker

import (
	"testing"

	"github.com/dgraph-io/dgraph/v25/protos/pb"
	"github.com/dgraph-io/dgraph/v25/raftwal"
	"github.com/stretchr/testify/require"
	"go.etcd.io/etcd/raft/v3/raftpb"
	"google.golang.org/protobuf/proto"
)

func TestTabletDropRejectsStaleRaftProposals(t *testing.T) {
	ds := raftwal.Init(t.TempDir())
	defer ds.Close()
	n := newNode(ds, 1, 1, "")

	require.NoError(t, n.applyCommitted(&pb.Proposal{TabletDropFence: 10}, 0))
	require.Equal(t, uint64(10), n.tabletDropFence.Load())

	// The requests passed their routing checks before the drop began but
	// are applied after the barrier. This includes schema updates (which
	// don't call Zero's commit oracle) and unfinished predicate moves.
	for _, p := range []*pb.Proposal{
		{RoutingVersion: 9, Mutations: &pb.Mutations{Edges: []*pb.DirectedEdge{{Attr: "0-p"}}}},
		{RoutingVersion: 9, Mutations: &pb.Mutations{Schema: []*pb.SchemaUpdate{{Predicate: "0-p"}}}},
		{RoutingVersion: 9, CleanPredicate: "0-p"},
	} {
		require.ErrorContains(t, n.applyCommitted(p, 0), "tablet")
	}

	require.NoError(t, n.applyCommitted(&pb.Proposal{TabletDropSeal: 10}, 0))
	// A delayed retry of the old destructive request must not execute when
	// a new incarnation can already have been created.
	require.NoError(t, n.applyCommitted(&pb.Proposal{
		Mutations: &pb.Mutations{TabletDropFence: 10, DropOp: pb.Mutations_ALL},
	}, 0))
	require.NoError(t, n.applyCommitted(&pb.Proposal{TabletDropFence: 5}, 0))
	require.Equal(t, uint64(10), n.tabletDropFence.Load())
}

func TestTabletDropMarkersSurviveSnapshotAndCheckpoint(t *testing.T) {
	ds := raftwal.Init(t.TempDir())
	defer ds.Close()
	n := newNode(ds, 1, 1, "")
	entry := func(index uint64, p *pb.Proposal) raftpb.Entry {
		data, err := proto.Marshal(p)
		require.NoError(t, err)
		return raftpb.Entry{Index: index, Term: 1, Type: raftpb.EntryNormal,
			Data: append(make([]byte, 8), data...)}
	}
	require.NoError(t, ds.Save(&raftpb.HardState{}, []raftpb.Entry{
		entry(1, &pb.Proposal{TabletDropFence: 20}),
		entry(2, &pb.Proposal{TabletDropSeal: 20}),
		entry(3, &pb.Proposal{TabletDropFence: 30}),
		entry(4, &pb.Proposal{TabletDropSeal: 30}),
	}, &raftpb.Snapshot{}))
	fence, seal, err := n.tabletDropAt(3)
	require.NoError(t, err)
	require.Equal(t, uint64(30), fence)
	require.Equal(t, uint64(20), seal)

	snap, err := proto.Marshal(&pb.Snapshot{Index: 2, TabletDropFence: 20, TabletDropSealed: 20})
	require.NoError(t, err)
	require.NoError(t, ds.CreateSnapshot(2, &raftpb.ConfState{}, snap))
	fence, seal, err = n.tabletDropAt(4)
	require.NoError(t, err)
	require.Equal(t, uint64(30), fence)
	require.Equal(t, uint64(30), seal)
}
