/*
 * SPDX-FileCopyrightText: © 2017-2026 Istari Digital, Inc.
 * SPDX-License-Identifier: Apache-2.0
 */

package query

import (
	"context"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dgraph-io/dgraph/v25/protos/pb"
	"github.com/dgraph-io/dgraph/v25/x"
)

// Compare with filtering each complete row independently. Parent rows can
// share a cursor, diverge, and meet again as shorter rows drop out.
func TestFilteredFirstAgainstFullTraversal(t *testing.T) {
	ctx := x.AttachNamespace(context.Background(), 7)
	rng := rand.New(rand.NewPCG(42, 17))
	degrees := []int{0, 1, 127, 128, 129, 639, 640, 641, 2687, 2688, 2689, 3100}
	for trial := range 48 {
		sg := filteredEdge(t, "~friend(first: 2, after: 0x5) @filter(eq(score, 1))")
		sg.Params.Count = []int{1, 2, 10, 128}[rng.IntN(4)]
		// Always include the first neighbor (9), then vary the match density.
		period := []uint64{1, 19, 137, 1601, 20000}[trial%5]
		matches := func(uid uint64) bool { return uid >= 9 && (uid-9)%period == 0 }
		rows := make([][]uint64, 2+rng.IntN(8))
		want := make([][]uint64, len(rows))
		sg.SrcUIDs = &pb.List{}
		// Alternate between a shared first and second page boundary.
		shared := []int{640, 128}[trial%2]
		for i := range rows {
			sg.SrcUIDs.Uids = append(sg.SrcUIDs.Uids, uint64(i+1))
			degree := degrees[rng.IntN(len(degrees))]
			if i < 2 {
				degree = 3100
			}
			rows[i] = []uint64{2, 5} // Before and exactly at the requested cursor.
			for j := 1; j <= degree; j++ {
				uid := uint64(5 + 4*j)
				if j != 1 && j != shared {
					uid += uint64(rng.IntN(3))
				}
				rows[i] = append(rows[i], uid)
				if matches(uid) && len(want[i]) < sg.Params.Count {
					want[i] = append(want[i], uid)
				}
			}
		}

		reads, filters := 0, 0
		last := make([]uint64, len(rows))
		run := func(_ context.Context, q *pb.Query) (*pb.Result, error) {
			require.Equal(t, sg.ReadTs, q.ReadTs)
			if q.SrcFunc != nil {
				filters++
				require.True(t, q.FilterPage)
				hits := &pb.List{}
				for _, uid := range q.UidList.Uids {
					if matches(uid) {
						hits.Uids = append(hits.Uids, uid)
					}
				}
				return &pb.Result{UidMatrix: []*pb.List{hits}, PagePlanConfirmed: true}, nil
			}
			reads++
			require.LessOrEqual(t, reads, 4, "trial %d", trial)
			result := &pb.Result{}
			for i, parent := range q.UidList.Uids {
				after := q.AfterUid
				if len(q.AfterUids) > 0 {
					require.Len(t, q.AfterUids, len(q.UidList.Uids))
					after = q.AfterUids[i]
					result.PagePlanConfirmed = true
				}
				if reads > 1 {
					require.Equal(t, last[parent-1], after, "trial %d parent %d", trial, parent)
				}
				row := rows[parent-1]
				start, _ := slices.BinarySearch(row, after+1)
				end := min(start+int(q.First), len(row))
				if end > start {
					last[parent-1] = row[end-1]
				}
				result.UidMatrix = append(result.UidMatrix, &pb.List{Uids: slices.Clone(row[start:end])})
			}
			return result, nil
		}

		task, err := createTaskQuery(ctx, sg)
		require.NoError(t, err)
		result, paged, err := sg.processFilteredEdge(ctx, task, run)
		require.NoError(t, err)
		require.True(t, paged, "trial %d unexpectedly fell back", trial)
		require.LessOrEqual(t, filters, reads)
		require.Len(t, result.UidMatrix, len(want))
		for i, row := range result.UidMatrix {
			require.True(t, slices.Equal(want[i], row.Uids),
				"trial %d parent %d: want %v, got %v", trial, i+1, want[i], row.Uids)
		}
	}
}
