/*
 * SPDX-FileCopyrightText: © 2017-2026 Istari Digital, Inc.
 * SPDX-License-Identifier: Apache-2.0
 */

package zero

import (
	"testing"

	"github.com/dgraph-io/dgraph/v25/conn"
	"github.com/dgraph-io/dgraph/v25/protos/pb"
	"github.com/stretchr/testify/require"
)

func TestTabletDropMembershipTransition(t *testing.T) {
	const dropped, kept, builtin = "0-target", "0-other", "0-dgraph.type"
	state := &pb.MembershipState{Counter: 10, Groups: map[uint32]*pb.Group{
		1: {Tablets: map[string]*pb.Tablet{
			dropped: {Predicate: dropped, GroupId: 1},
			kept:    {Predicate: kept, GroupId: 1},
			builtin: {Predicate: builtin, GroupId: 1},
		}},
		2: {Tablets: map[string]*pb.Tablet{}},
	}}
	s := &Server{state: state}
	n := &node{Node: &conn.Node{}, server: s}
	s.Lock()
	defer s.Unlock()

	require.NoError(t, n.applyTabletDrop(&pb.TabletDrop{Predicate: dropped, StartTs: 1}))
	require.Equal(t, uint64(10), state.TabletDrop.Fence)
	require.Contains(t, state.Groups[1].Tablets, dropped)
	require.Error(t, n.handleTablet(&pb.Tablet{Predicate: dropped, GroupId: 2, Force: true}))
	require.Error(t, n.applyTabletDrop(&pb.TabletDrop{Predicate: dropped, Fence: 9, Finish: true}))
	require.Contains(t, state.Groups[1].Tablets, dropped)

	state.Counter = 11
	require.NoError(t, n.applyTabletDrop(&pb.TabletDrop{Predicate: dropped, Fence: 10, Finish: true}))
	require.NotContains(t, state.Groups[1].Tablets, dropped)
	require.Contains(t, state.Groups[1].Tablets, kept)
	require.Nil(t, state.TabletDrop)
	require.Equal(t, uint64(11), state.LastTabletDrop)

	require.NoError(t, n.handleTablet(&pb.Tablet{Predicate: dropped, GroupId: 2}))
	require.Error(t, n.applyTabletDrop(&pb.TabletDrop{Predicate: dropped, Fence: 10, Finish: true}))
	require.Contains(t, state.Groups[2].Tablets, dropped)

	state.Counter = 12
	require.NoError(t, n.applyTabletDrop(&pb.TabletDrop{All: true, StartTs: 2}))
	state.Counter = 13
	require.NoError(t, n.applyTabletDrop(&pb.TabletDrop{All: true, Fence: 12, Finish: true}))
	require.Empty(t, state.Groups[2].Tablets)
	require.Len(t, state.Groups[1].Tablets, 1)
	require.Contains(t, state.Groups[1].Tablets, builtin)
}
