/*
 * SPDX-FileCopyrightText: © 2017-2026 Istari Digital, Inc.
 * SPDX-License-Identifier: Apache-2.0
 */

package query

import (
	"context"
	"errors"
	"math"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dgraph-io/dgraph/v25/algo"
	"github.com/dgraph-io/dgraph/v25/dql"
	"github.com/dgraph-io/dgraph/v25/protos/pb"
	"github.com/dgraph-io/dgraph/v25/worker"
	"github.com/dgraph-io/dgraph/v25/x"
)

func filteredEdge(t *testing.T, edge string) *SubGraph {
	t.Helper()
	q, err := dql.Parse(dql.Request{Str: "{ q(func: uid(1)) { " + edge + " { uid } } }"})
	require.NoError(t, err)
	root, err := ToSubGraph(context.Background(), q.Query[0])
	require.NoError(t, err)
	sg := root.Children[0]
	sg.SrcUIDs = root.SrcUIDs
	sg.recurse(func(g *SubGraph) { g.ReadTs = 123 })
	return sg
}

func TestCanPageFilteredEdges(t *testing.T) {
	for _, edge := range []string{
		"friend(first: 10) @filter(eq(score, 1))",
		"friend(first: 128) @filter(eq(score, 1))",
		"~friend(first: 2, after: 0x5) @filter(eq(score, [1, 2]))",
	} {
		require.True(t, filteredEdge(t, edge).canPageFilteredEdges(), edge)
	}
	for _, edge := range []string{
		"friend(first: 10)",
		"friend @filter(eq(score, 1))",
		"friend(first: -1) @filter(eq(score, 1))",
		"friend(first: 129) @filter(eq(score, 1))",
		"friend(first: 1) @filter(gt(score, 1))",
		"friend(first: 1, offset: 2) @filter(eq(score, 1))",
		"friend(first: 1, orderasc: score) @filter(eq(score, 1))",
		"friend(first: 1) @filter(eq(score, 1)) @facets",
		"friend(first: 1) @filter(eq(score, 1)) @cascade",
		"friend(first: 1) @filter(eq(count(friend), 1))",
		"friend(first: 1) @filter(eq(score, 1) AND has(name))",
		"friend(first: 1) @filter(NOT eq(score, 1))",
		"friend(first: 1) @filter(type(Person))",
	} {
		require.False(t, filteredEdge(t, edge).canPageFilteredEdges(), edge)
	}
}

// Give the first parent enough matches immediately, the second and third
// different page boundaries, and the last no edges. A UID can occur in more
// than one row, including on different pages.
func TestFilteredFirstPerParent(t *testing.T) {
	ctx := x.AttachNamespace(context.Background(), 7)
	sg := filteredEdge(t, "~friend(first: 2, after: 0x5) @filter(eq(score, [1,2]))")
	sg.SrcUIDs = &pb.List{Uids: []uint64{11, 22, 33, 44}}
	seq := func(start, n int) *pb.List {
		row := &pb.List{}
		for i := range n {
			row.Uids = append(row.Uids, uint64(start+i))
		}
		return row
	}
	sg.uidMatrix = []*pb.List{seq(6, 128), seq(100, 128), seq(300, 128), {}}
	sg.DestUIDs = algo.MergeSorted(sg.uidMatrix)
	var reads, filters int
	run := func(_ context.Context, q *pb.Query) (*pb.Result, error) {
		require.Equal(t, sg.ReadTs, q.ReadTs)
		if q.SrcFunc != nil {
			filters++
			require.Equal(t, x.NamespaceAttr(7, "score"), q.Attr)
			require.Equal(t, []string{"1", "2"}, q.SrcFunc.Args)
			require.Equal(t, int32(math.MaxInt32), q.First)
			matches := &pb.List{Uids: []uint64{7, 101, 250, 1040, 1041, 1042}}
			algo.IntersectWith(matches, q.UidList, matches)
			return &pb.Result{UidMatrix: []*pb.List{matches}}, nil
		}
		reads++
		require.True(t, q.Reverse)
		require.Equal(t, x.NamespaceAttr(7, "friend"), q.Attr)
		if reads == 1 {
			require.Equal(t, []uint64{22, 33}, q.UidList.Uids)
			require.Equal(t, uint64(5), q.AfterUid)
			return &pb.Result{UidMatrix: []*pb.List{seq(100, int(q.First)), seq(300, int(q.First))}}, nil
		}
		require.Equal(t, []uint64{33}, q.UidList.Uids)
		require.Equal(t, uint64(939), q.AfterUid)
		return &pb.Result{UidMatrix: []*pb.List{seq(940, 120)}}, nil
	}
	require.NoError(t, sg.pageFilteredEdges(ctx, run))
	require.Equal(t, 2, reads)
	require.Equal(t, 3, filters)
	for i, want := range [][]uint64{{7, 101}, {101, 250}, {1040, 1041}, {}} {
		require.True(t, slices.Equal(want, sg.uidMatrix[i].Uids), "row %d: %v", i, sg.uidMatrix[i])
	}
	require.Equal(t, []uint64{7, 101, 250, 1040, 1041}, sg.DestUIDs.Uids)
	metrics := make(map[string]uint64)
	calculateMetrics(sg, metrics)
	require.Equal(t, uint64(7), metrics["~friend"])
	// These are the distinct candidates per page, not the size of the last page.
	require.Equal(t, uint64(222+128+712+120), metrics["score"])
}

func TestFilteredFirstSparse(t *testing.T) {
	ctx := x.AttachNamespace(context.Background(), 0)
	for _, last := range []uint64{0, 128, 129, 640, 641, 2688, 4000} {
		sg := filteredEdge(t, "friend(first: 2) @filter(eq(score, 1))")
		var reads int
		run := func(_ context.Context, q *pb.Query) (*pb.Result, error) {
			row := &pb.List{}
			if q.SrcFunc == nil {
				reads++
				require.LessOrEqual(t, reads, 4)
				for u := q.AfterUid + 1; u <= 4000 && len(row.Uids) < int(q.First); u++ {
					row.Uids = append(row.Uids, u)
				}
			} else if last != 0 {
				for _, uid := range []uint64{1, last} {
					if slices.Contains(q.UidList.Uids, uid) {
						row.Uids = append(row.Uids, uid)
					}
				}
			}
			return &pb.Result{UidMatrix: []*pb.List{row}}, nil
		}
		initial, err := run(ctx, &pb.Query{First: filterPageSize})
		require.NoError(t, err)
		sg.uidMatrix = initial.UidMatrix
		sg.DestUIDs = algo.MergeSorted(sg.uidMatrix)
		require.NoError(t, sg.pageFilteredEdges(ctx, run))
		if last == 0 {
			require.Empty(t, sg.DestUIDs.Uids)
			require.Equal(t, 2, reads, "no hits on the first page should go straight to the tail")
		} else {
			require.Equal(t, []uint64{1, last}, sg.uidMatrix[0].Uids)
		}
		if last == 128 {
			require.Equal(t, 1, reads)
		}
	}
}

func TestFilteredFirstErrors(t *testing.T) {
	ctx, cancel := context.WithCancel(x.AttachNamespace(context.Background(), 0))
	defer cancel()
	sg := filteredEdge(t, "friend(first: 1) @filter(eq(score, 1))")
	sg.DestUIDs = &pb.List{Uids: []uint64{1}}
	sg.uidMatrix = []*pb.List{sg.DestUIDs}
	fail := errors.New("filter failed")
	run := func(context.Context, *pb.Query) (*pb.Result, error) { return nil, fail }
	require.ErrorIs(t, sg.pageFilteredEdges(ctx, run), fail)
	cancel()
	require.ErrorIs(t, sg.pageFilteredEdges(ctx, run), context.Canceled)
}

func TestFilteredFirstMissingPredicate(t *testing.T) {
	ctx := x.AttachNamespace(context.Background(), 0)
	missing := errors.New(worker.ErrNonExistentTabletMessage)
	for _, firstPage := range []bool{true, false} {
		sg := filteredEdge(t, "friend(first: 2) @filter(eq(score, 1))")
		row := &pb.List{}
		for uid := uint64(1); uid <= filterPageSize; uid++ {
			row.Uids = append(row.Uids, uid)
		}
		sg.uidMatrix = []*pb.List{row}
		sg.DestUIDs = algo.MergeSorted(sg.uidMatrix)
		run := func(_ context.Context, q *pb.Query) (*pb.Result, error) {
			if q.SrcFunc == nil {
				return &pb.Result{UidMatrix: []*pb.List{{Uids: []uint64{129}}}}, nil
			}
			if firstPage || q.UidList.Uids[0] == 129 {
				return nil, missing
			}
			return &pb.Result{UidMatrix: []*pb.List{{Uids: []uint64{1}}}}, nil
		}
		err := sg.pageFilteredEdges(ctx, run)
		if firstPage {
			require.NoError(t, err)
			require.True(t, sg.Filters[0].UnknownAttr)
			require.Empty(t, sg.DestUIDs.Uids)
		} else {
			// Never return a partial result when a later page fails.
			require.ErrorIs(t, err, missing)
		}
	}
}
