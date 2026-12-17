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

	"github.com/dgraph-io/dgraph/v25/posting"
	"github.com/dgraph-io/dgraph/v25/protos/pb"
	"github.com/dgraph-io/dgraph/v25/schema"
	"github.com/dgraph-io/dgraph/v25/x"
)

func TestFilteredPageWorker(t *testing.T) {
	const ns = 9925 // Keep the suite's shared schema intact.
	ctx := x.AttachNamespace(context.Background(), ns)
	if schema.State() == nil {
		schema.Init(nil)
	}
	parsed, err := schema.ParseWithNamespace(`
		page.link: [uid] .
		page.label: string .
		page.indexed: string @index(trigram) .
	`, ns)
	require.NoError(t, err)
	defer schema.State().DeletePredsForNs(ns)
	for _, pred := range parsed.Preds {
		schema.State().Set(pred.Predicate, pred)
	}

	// The integration suite owns the process-wide posting store. Keep all
	// fixture data, including empty rows, in this query's local cache.
	link := x.NamespaceAttr(ns, "page.link")
	label := x.NamespaceAttr(ns, "page.label")
	txn := posting.NewTxn(10)
	qs := &queryState{cache: posting.NewLocalCache(txn.StartTs)}
	const parents = 512 // Enough to split the edge task across two goroutines.
	for parent := uint64(1); parent <= parents; parent++ {
		list, err := qs.cache.GetFromDelta(x.DataKey(link, parent))
		require.NoError(t, err)
		if parent != 1 && parent != parents {
			continue
		}
		for _, uid := range []uint64{10, 20, 30, 40} {
			require.NoError(t, list.AddMutationWithIndex(ctx, &pb.DirectedEdge{
				Entity: parent, Attr: link, ValueId: uid, ValueType: pb.Posting_UID,
				Op: pb.DirectedEdge_SET,
			}, txn))
		}
	}
	for uid, value := range map[uint64]string{10: "abc", 20: "other"} {
		list, err := qs.cache.GetFromDelta(x.DataKey(label, uid))
		require.NoError(t, err)
		require.NoError(t, list.AddMutationWithIndex(ctx, &pb.DirectedEdge{
			Entity: uid, Attr: label, Value: []byte(value), ValueType: pb.Posting_STRING,
			Op: pb.DirectedEdge_SET,
		}, txn))
	}

	t.Run("only unindexed equality confirms a page", func(t *testing.T) {
		q := &pb.Query{
			ReadTs: txn.StartTs, Attr: label, UidList: &pb.List{Uids: []uint64{10, 20}},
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

		q.Attr = x.NamespaceAttr(ns, "page.indexed")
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
			ReadTs: txn.StartTs, Attr: link, UidList: &pb.List{Uids: make([]uint64, parents)},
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
