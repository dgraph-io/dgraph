/*
 * SPDX-FileCopyrightText: © 2017-2026 Istari Digital, Inc.
 * SPDX-License-Identifier: Apache-2.0
 */

package worker

import (
	"context"
	"math"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dgraph-io/badger/v4"
	"github.com/dgraph-io/dgraph/v25/posting"
	"github.com/dgraph-io/dgraph/v25/protos/pb"
	"github.com/dgraph-io/dgraph/v25/schema"
	"github.com/dgraph-io/dgraph/v25/x"
)

func TestFilteredPageWorker(t *testing.T) {
	ctx := context.Background()
	db, err := badger.OpenManaged(badger.DefaultOptions("").WithInMemory(true).WithLogger(nil))
	require.NoError(t, err)
	defer func() { require.NoError(t, db.Close()) }()
	posting.Init(db, 0, false)
	defer posting.Cleanup()
	require.NoError(t, schema.ParseBytes([]byte(`
		page.link: [uid] .
		page.label: string .
		page.indexed: string @index(trigram) .
	`), 1))
	link := x.AttrInRootNamespace("page.link")
	label := x.AttrInRootNamespace("page.label")
	txn := posting.NewTxn(5)
	const parents = 512 // Enough to split the edge task across two goroutines.
	for _, parent := range []uint64{1, parents} {
		for _, uid := range []uint64{10, 20, 30, 40} {
			require.NoError(t, runMutation(ctx, &pb.DirectedEdge{
				Entity: parent, Attr: link, ValueId: uid, ValueType: pb.Posting_UID,
				Op: pb.DirectedEdge_SET,
			}, txn))
		}
	}
	require.NoError(t, runMutation(ctx, &pb.DirectedEdge{
		Entity: 10, Attr: label, Value: []byte("abc"), ValueType: pb.Posting_STRING,
		Op: pb.DirectedEdge_SET,
	}, txn))
	txn.Update()
	writer := posting.NewTxnWriter(db)
	require.NoError(t, txn.CommitToDisk(writer, 7))
	require.NoError(t, writer.Flush())
	qs := &queryState{cache: posting.NoCache(10)}

	t.Run("only unindexed equality confirms a page", func(t *testing.T) {
		q := &pb.Query{
			ReadTs: 10, Attr: label, UidList: &pb.List{Uids: []uint64{10, 20}},
			SrcFunc: &pb.SrcFunction{Name: "eq", Args: []string{"abc", "xy"}},
		}
		ordinary, err := qs.helpProcessTask(ctx, q, 1)
		require.NoError(t, err)
		require.False(t, ordinary.PagePlanConfirmed)
		require.Equal(t, []uint64{10}, ordinary.UidMatrix[0].Uids)
		q.FilterPage = true
		paged, err := qs.helpProcessTask(ctx, q, 1)
		require.NoError(t, err)
		require.True(t, paged.PagePlanConfirmed)
		require.Equal(t, ordinary.UidMatrix, paged.UidMatrix)

		q.Attr = x.AttrInRootNamespace("page.indexed")
		for _, n := range []int{2, 128, 130} {
			q.UidList.Uids = make([]uint64, n)
			for i := range q.UidList.Uids {
				q.UidList.Uids[i] = uint64(i + 1)
			}
			res, err := qs.helpProcessTask(ctx, q, 1)
			require.NoError(t, err)
			require.False(t, res.PagePlanConfirmed)
			require.Empty(t, res.UidMatrix)
		}
	})

	t.Run("per-source cursors", func(t *testing.T) {
		q := &pb.Query{
			ReadTs: 10, Attr: link, UidList: &pb.List{Uids: make([]uint64, parents)},
			AfterUids: make([]uint64, parents), First: 1,
		}
		for i := range parents {
			q.UidList.Uids[i] = uint64(i + 1)
		}
		q.AfterUids[0], q.AfterUids[parents-1] = 10, 30
		res, err := qs.helpProcessTask(ctx, q, 1)
		require.NoError(t, err)
		require.True(t, res.PagePlanConfirmed)
		require.Equal(t, []uint64{20}, res.UidMatrix[0].Uids)
		require.Equal(t, []uint64{40}, res.UidMatrix[parents-1].Uids)
		q.First = math.MaxInt32
		res, err = qs.helpProcessTask(ctx, q, 1)
		require.NoError(t, err)
		require.True(t, res.PagePlanConfirmed)
		require.Equal(t, []uint64{20, 30, 40}, res.UidMatrix[0].Uids)
		require.Equal(t, []uint64{40}, res.UidMatrix[parents-1].Uids)
	})

	t.Run("invalid cursors", func(t *testing.T) {
		for _, q := range []*pb.Query{
			{Attr: link, AfterUids: []uint64{1}},
			{Attr: link, AfterUids: []uint64{1}, UidList: &pb.List{Uids: []uint64{1, 2}}},
			{Attr: link, AfterUids: []uint64{1}, UidList: &pb.List{Uids: []uint64{1}}, AfterUid: 1},
			{Attr: label, AfterUids: []uint64{1}, UidList: &pb.List{Uids: []uint64{1}}},
		} {
			_, err := qs.helpProcessTask(ctx, q, 1)
			require.ErrorContains(t, err, "after_uids")
		}
	})
}
