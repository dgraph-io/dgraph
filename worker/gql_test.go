//go:build gql_experiment

/*
 * SPDX-License-Identifier: Apache-2.0
 */

package worker

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dgraph-io/dgraph/v25/conn"
	"github.com/dgraph-io/dgraph/v25/gql"
	"github.com/dgraph-io/dgraph/v25/posting"
	"github.com/dgraph-io/dgraph/v25/protos/pb"
	"github.com/dgraph-io/dgraph/v25/x"
)

// TestFerryTabletLoss tests a missing assignment during a local read.
// A clerk must see a failure instead of an empty sailing list. Both lookup
// stages must stop without asking Zero for a replacement.
func TestFerryTabletLoss(t *testing.T) {
	// No Zero connection exists. Remove each tablet just before its lookup,
	// once at dispatch and once after the timestamp and checksum waits.
	old := gr
	t.Cleanup(func() { gr = old })
	gr = &groupi{gid: 1, Node: &node{Node: &conn.Node{Id: 1}}, tablets: make(map[string]*pb.Tablet)}
	posting.Oracle().ProcessDelta(&pb.OracleDelta{MaxAssigned: 1})
	for _, link := range []string{"booked", "on_street"} {
		ctx := gql.WithRead(t.Context(), 7, 1, link)
		for _, attr := range x.NamespaceAttrList(7, []string{"dgraph.type", link}) {
			for _, removeAt := range []int{1, 2} {
				InitTablet(attr)
				visits := 0
				request := gql.ObserveTasks(ctx, func(context.Context) {
					visits++
					if visits == removeAt {
						gr.Lock()
						delete(gr.tablets, attr)
						gr.Unlock()
					}
				})
				result, err := ProcessTaskOverNetwork(request, &pb.Query{Attr: attr, ReadTs: 1})
				require.ErrorIs(t, err, errUnservedTablet)
				require.NotContains(t, err.Error(), ErrNonExistentTabletMessage)
				require.Nil(t, result)
				require.Equal(t, removeAt, visits)
			}
		}
	}
}

// TestFerryLocalAssignment tests the snapshot's local routing constraints.
// To avoid showing another company's tickets or waiting on a remote server,
// only the configured tenant, predicates, direction and snapshot may pass.
func TestFerryLocalAssignment(t *testing.T) {
	old := gr
	t.Cleanup(func() { gr = old })
	attr := x.NamespaceAttr(7, "booked")
	tablet := &pb.Tablet{GroupId: 1, Predicate: attr, MoveTs: 2}
	gr = &groupi{gid: 1, tablets: map[string]*pb.Tablet{attr: tablet}}
	ctx := gql.WithRead(t.Context(), 7, 2, "booked")
	q := &pb.Query{Attr: attr, ReadTs: 2}
	gid, local, err := taskGroup(ctx, q)
	require.NoError(t, err)
	require.True(t, local)
	require.Equal(t, uint32(1), gid)
	for _, wrong := range []*pb.Query{
		{Attr: x.NamespaceAttr(8, "booked"), ReadTs: 2},
		{Attr: x.NamespaceAttr(7, "name"), ReadTs: 2},
		{Attr: attr, ReadTs: 3},
		{Attr: attr, ReadTs: 2, Reverse: true},
	} {
		_, _, err = taskGroup(ctx, wrong)
		require.ErrorIs(t, err, errUnservedTablet)
	}
	tablet.MoveTs = 3
	_, _, err = taskGroup(ctx, q)
	require.ErrorIs(t, err, errUnservedTablet)
	tablet.MoveTs, tablet.GroupId = 2, 2
	_, _, err = taskGroup(ctx, q)
	require.ErrorIs(t, err, errUnservedTablet)

	// An ordinary read still resolves the same remote group.
	gid, local, err = taskGroup(t.Context(), q)
	require.NoError(t, err)
	require.False(t, local)
	require.Equal(t, uint32(2), gid)
}

// TestFerryMappingBoundary tests the predicate checked at both worker lookups.
// A planner with access to streets must never get booking data. Even when
// both tablets are local, only the selected link and type information may pass.
func TestFerryMappingBoundary(t *testing.T) {
	old := gr
	t.Cleanup(func() { gr = old })
	gr = &groupi{gid: 1, tablets: make(map[string]*pb.Tablet)}
	for _, pred := range []string{"dgraph.type", "booked", "on_street", "unrelated"} {
		attr := x.NamespaceAttr(7, pred)
		gr.tablets[attr] = &pb.Tablet{GroupId: 1, Predicate: attr}
	}
	for _, link := range []string{"booked", "on_street", "", "unrelated"} {
		ctx := gql.WithRead(t.Context(), 7, 2, link)
		for attr := range gr.tablets {
			_, local, err := taskGroup(ctx, &pb.Query{Attr: attr, ReadTs: 2})
			require.True(t, local)
			if (link == "booked" || link == "on_street") &&
				(attr == x.NamespaceAttr(7, "dgraph.type") || attr == x.NamespaceAttr(7, link)) {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, errUnservedTablet)
			}
		}
	}
}
