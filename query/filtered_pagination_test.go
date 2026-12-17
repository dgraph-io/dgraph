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
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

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
	initial := []*pb.List{pageUIDs(6, 128), pageUIDs(100, 128), pageUIDs(300, 128), {}}
	var reads, filters int
	run := func(_ context.Context, q *pb.Query) (*pb.Result, error) {
		require.Equal(t, sg.ReadTs, q.ReadTs)
		if q.SrcFunc != nil {
			filters++
			require.True(t, q.FilterPage)
			require.Equal(t, x.NamespaceAttr(7, "score"), q.Attr)
			require.Equal(t, []string{"1", "2"}, q.SrcFunc.Args)
			require.Equal(t, int32(math.MaxInt32), q.First)
			matches := &pb.List{Uids: []uint64{7, 101, 250, 1040, 1041, 1042}}
			algo.IntersectWith(matches, q.UidList, matches)
			return &pb.Result{UidMatrix: []*pb.List{matches}, PagePlanConfirmed: true}, nil
		}
		reads++
		require.True(t, q.Reverse)
		require.Equal(t, x.NamespaceAttr(7, "friend"), q.Attr)
		if reads == 1 {
			require.Equal(t, []uint64{22, 33}, q.UidList.Uids)
			require.Zero(t, q.AfterUid)
			require.Equal(t, []uint64{227, 427}, q.AfterUids)
			require.Equal(t, int32(512), q.First)
			return &pb.Result{PagePlanConfirmed: true,
				UidMatrix: []*pb.List{pageUIDs(228, 512), pageUIDs(428, 512)}}, nil
		}
		require.Equal(t, []uint64{33}, q.UidList.Uids)
		require.Equal(t, uint64(939), q.AfterUid)
		return &pb.Result{UidMatrix: []*pb.List{pageUIDs(940, 120)}}, nil
	}
	rows, err := sg.pageFilteredEdges(ctx, initial, run)
	require.NoError(t, err)
	require.Equal(t, 2, reads)
	require.Equal(t, 3, filters)
	for i, want := range [][]uint64{{7, 101}, {101, 250}, {1040, 1041}, {}} {
		require.True(t, slices.Equal(want, rows[i].Uids), "row %d: %v", i, rows[i])
	}
	require.Equal(t, []uint64{7, 101, 250, 1040, 1041}, algo.MergeSorted(rows).Uids)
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
			return &pb.Result{UidMatrix: []*pb.List{row}, PagePlanConfirmed: q.FilterPage}, nil
		}
		task, err := createTaskQuery(ctx, sg)
		require.NoError(t, err)
		result, paged, err := sg.processFilteredEdge(ctx, task, run)
		require.NoError(t, err)
		require.True(t, paged)
		if last == 0 {
			require.Empty(t, result.UidMatrix[0].Uids)
			require.Equal(t, 2, reads, "no hits on the first page should go straight to the tail")
		} else {
			require.Equal(t, []uint64{1, last}, result.UidMatrix[0].Uids)
		}
		if last > 640 {
			require.Equal(t, 3, reads, "no hits on the second page should go straight to the tail")
		}
		if last == 128 {
			require.Equal(t, 1, reads)
		}
	}
}

func TestFilteredFirstSingleRead(t *testing.T) {
	ctx := x.AttachNamespace(context.Background(), 0)
	for _, readErr := range []error{nil, errors.New(worker.ErrNonExistentTabletMessage)} {
		sg := filteredEdge(t, "friend(first: 1) @filter(eq(score, 1))")
		task, err := createTaskQuery(ctx, sg)
		require.NoError(t, err)
		original := &pb.Result{UidMatrix: []*pb.List{pageUIDs(1, filterPageSize-1)}}
		calls := 0
		run := func(_ context.Context, q *pb.Query) (*pb.Result, error) {
			calls++
			require.Equal(t, int32(filterPageSize), q.First)
			return original, readErr
		}
		result, paged, err := sg.processFilteredEdge(ctx, task, run)
		require.ErrorIs(t, err, readErr)
		require.False(t, paged)
		require.Same(t, original, result)
		require.Equal(t, 1, calls)
	}
}

func TestFilteredFirstFallback(t *testing.T) {
	ctx := x.AttachNamespace(context.Background(), 7)
	for _, tc := range []struct {
		name   string
		failAt int
		err    error
	}{
		{"indexed or old filter worker", 2, nil},
		{"missing filter predicate", 2, errors.New(worker.ErrNonExistentTabletMessage)},
		{"later edge fails", 3, errors.New("edge failed")},
		{"later filter changes plan", 4, nil},
		{"later filter fails", 4, errors.New("filter failed")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sg := filteredEdge(t, "~friend(first: 2, after: 0x5) @filter(eq(score, 1))")
			sg.SrcUIDs = &pb.List{Uids: []uint64{11, 22}}
			task, err := createTaskQuery(ctx, sg)
			require.NoError(t, err)
			full := &pb.Result{UidMatrix: []*pb.List{pageUIDs(6, 200), pageUIDs(7, 200)}}
			calls := 0
			run := func(_ context.Context, q *pb.Query) (*pb.Result, error) {
				calls++
				require.Equal(t, sg.ReadTs, q.ReadTs)
				if calls == tc.failAt+1 {
					require.NotSame(t, task, q)
					require.True(t, q.Reverse)
					require.Equal(t, x.NamespaceAttr(7, "friend"), q.Attr)
					require.Equal(t, int32(math.MaxInt32), q.First)
					require.Equal(t, uint64(5), q.AfterUid)
					require.Empty(t, q.AfterUids)
					require.Equal(t, sg.SrcUIDs.Uids, q.UidList.Uids)
					require.Nil(t, q.SrcFunc)
					require.False(t, q.FilterPage)
					require.Empty(t, q.Order.UidMatrix)
					return full, nil
				}
				if calls == tc.failAt {
					// Old workers may return convincing but unsafe matches.
					return &pb.Result{UidMatrix: []*pb.List{pageUIDs(6, 2), pageUIDs(7, 2)}}, tc.err
				}
				switch calls {
				case 1:
					return &pb.Result{UidMatrix: []*pb.List{pageUIDs(6, 128), pageUIDs(7, 128)}}, nil
				case 2:
					return &pb.Result{PagePlanConfirmed: true, UidMatrix: []*pb.List{pageUIDs(7, 1)}}, nil
				default:
					return &pb.Result{PagePlanConfirmed: true,
						UidMatrix: []*pb.List{pageUIDs(134, 72), pageUIDs(135, 72)}}, nil
				}
			}
			result, paged, err := sg.processFilteredEdge(ctx, task, run)
			require.NoError(t, err)
			require.False(t, paged)
			require.Same(t, full, result)
			require.Equal(t, tc.failAt+1, calls)
			require.Nil(t, sg.uidMatrix)
			require.Nil(t, sg.DestUIDs)
			require.Nil(t, sg.Filters[0].SrcUIDs)
			require.Nil(t, sg.Filters[0].DestUIDs)
			require.False(t, sg.Filters[0].UnknownAttr)
			if tc.failAt == 4 {
				metrics := make(map[string]uint64)
				calculateMetrics(sg, metrics)
				require.Equal(t, uint64(6), metrics["~friend"])
				require.Equal(t, uint64(129+73), metrics["score"])
			}
		})
	}
}

func TestFilteredFirstNoRetryOnCancellation(t *testing.T) {
	ctx := x.AttachNamespace(context.Background(), 0)
	for _, fail := range []error{context.Canceled, context.DeadlineExceeded,
		status.Error(codes.Canceled, "canceled"), status.Error(codes.DeadlineExceeded, "timeout")} {
		sg := filteredEdge(t, "friend(first: 1) @filter(eq(score, 1))")
		task, err := createTaskQuery(ctx, sg)
		require.NoError(t, err)
		calls := 0
		run := func(_ context.Context, q *pb.Query) (*pb.Result, error) {
			calls++
			if calls == 1 {
				return &pb.Result{UidMatrix: []*pb.List{pageUIDs(1, filterPageSize)}}, nil
			}
			return nil, fail
		}
		_, _, err = sg.processFilteredEdge(ctx, task, run)
		require.ErrorIs(t, err, fail)
		require.Equal(t, 2, calls)
	}
}

func pageUIDs(start, n int) *pb.List {
	row := &pb.List{Uids: make([]uint64, n)}
	for i := range row.Uids {
		row.Uids[i] = uint64(start + i)
	}
	return row
}
