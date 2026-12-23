/*
 * SPDX-FileCopyrightText: © 2017-2026 Istari Digital, Inc.
 * SPDX-License-Identifier: Apache-2.0
 */

package posting

import (
	"math"
	"math/rand"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	bpb "github.com/dgraph-io/badger/v4/pb"
	"github.com/dgraph-io/dgraph/v25/codec"
	"github.com/dgraph-io/dgraph/v25/protos/pb"
	"github.com/dgraph-io/dgraph/v25/x"
)

// These tests share the startup configuration and posting store. Run serially.
func setSplitIndexIntersection(t testing.TB, enabled bool) {
	t.Helper()
	previous := x.Config.EnableSplitIndexIntersection
	x.Config.EnableSplitIndexIntersection = enabled
	t.Cleanup(func() { x.Config.EnableSplitIndexIntersection = previous })
}

func TestSplitIndexFeatureFlag(t *testing.T) {
	f := newSplitCleanupFixture(t, "index")
	f.seed(t)

	// Leave the middle part absent so a read of it is observable. The
	// original iterator starts at the cursor, in that missing part. The
	// optimized path can jump straight to the first candidate in the last part.
	l := NewList(f.key, &pb.PostingList{Splits: []uint64{1, 90, 100}}, 10)
	opt := ListOptions{ReadTs: 10, AfterUid: 91, Intersect: &pb.List{Uids: []uint64{100}}}
	require.False(t, x.Config.EnableSplitIndexIntersection)
	_, err := l.Uids(opt)
	require.Error(t, err)

	setSplitIndexIntersection(t, true)
	got, err := l.Uids(opt)
	require.NoError(t, err)
	require.Equal(t, []uint64{100}, got.Uids)

	// A missing part must still surface an error if it contains a candidate.
	opt.Intersect.Uids = []uint64{95}
	_, err = l.Uids(opt)
	require.Error(t, err)
}

// Seed real Badger split keys. Each part contains odd UIDs only.
func oddSplitIndex(t testing.TB, parts, width int) *List {
	t.Helper()
	key := x.IndexKey(x.AttrInRootNamespace("split-intersection"), t.Name())
	var splits []uint64
	var kvs []*bpb.KV
	for i := 0; i < parts; i++ {
		start := 1 + uint64(i*width*2)
		splits = append(splits, start)
		values := make([]uint64, width)
		for j := range values {
			values[j] = start + 2*uint64(j)
		}
		pack := codec.Encode(values, blockSize)
		kv := MarshalPostingList(&pb.PostingList{Pack: pack}, nil)
		codec.FreePack(pack)
		part, err := x.SplitKey(key, start)
		require.NoError(t, err)
		kv.Key, kv.Version = part, 10
		kvs = append(kvs, kv)
	}
	root := MarshalPostingList(&pb.PostingList{Splits: splits}, nil)
	root.Key, root.Version = key, 10
	require.NoError(t, writePostingListToDisk(append(kvs, root)))
	l, err := readPostingListFromDisk(key, pstore, 10)
	require.NoError(t, err)
	require.Equal(t, splits, l.plist.Splits)
	return l
}

func TestSplitIndexIntersection(t *testing.T) {
	setSplitIndexIntersection(t, true)
	f := newSplitCleanupFixture(t, "index")
	f.seed(t)
	l := f.read(t, 10, []uint64{2, 3, 100, 101})
	for _, tc := range []struct {
		after    uint64
		in, want []uint64
	}{
		{0, nil, nil},
		{0, []uint64{0, 0, 2, 2, 3}, []uint64{2, 3}},
		{math.MaxUint64, []uint64{2, 2, 3}, nil},
		{0, []uint64{1, 2, 3, 99, 100, 101, 102}, []uint64{2, 3, 100, 101}},
		{2, []uint64{2, 3, 3, 99, 100, 101}, []uint64{3, 100, 101}},
		{99, []uint64{1, 3, 100, 101}, []uint64{100, 101}},
		{100, []uint64{100, 101}, []uint64{101}},
		{101, []uint64{100, 101, 102}, nil},
		{0, []uint64{4, 7, 99, 102, 3000}, nil},
		{0, []uint64{100, math.MaxUint64}, []uint64{100}},
	} {
		candidates := slices.Clone(tc.in)
		out, err := l.Uids(ListOptions{ReadTs: 10, AfterUid: tc.after, Intersect: &pb.List{Uids: candidates}})
		require.NoError(t, err)
		require.True(t, slices.Equal(tc.want, out.Uids), "%v: want %v, got %v", tc, tc.want, out.Uids)
		require.Equal(t, tc.in, candidates)
	}
	_, err := l.Uids(ListOptions{ReadTs: 9, Intersect: &pb.List{}})
	require.Error(t, err)
	// A newer mutation must keep using the MVCC path.
	txn := Txn{StartTs: 11}
	addMutationHelper(t, l, &pb.DirectedEdge{ValueId: 2}, Del, &txn)
	require.NoError(t, l.commitMutation(11, 12))
	for ts, want := range map[uint64][]uint64{10: {2, 3, 101}, 12: {3, 101}} {
		out, err := l.Uids(ListOptions{ReadTs: ts, Intersect: &pb.List{Uids: []uint64{2, 3, 101}}})
		require.NoError(t, err)
		require.Equal(t, want, out.Uids)
	}
}

func TestSplitIndexVersionAndEmptyPart(t *testing.T) {
	setSplitIndexIntersection(t, true)
	f := newSplitCleanupFixture(t, "index")
	f.seed(t)
	old := f.read(t, 10, []uint64{2, 3, 100, 101})
	// The replacement part is newer than the old parent. Reads of that
	// parent must use its timestamp even if the request has a later one.
	key, err := x.SplitKey(f.key, 100)
	require.NoError(t, err)
	kv := MarshalPostingList(&pb.PostingList{}, nil)
	kv.Key, kv.Version = key, 20
	root := MarshalPostingList(&pb.PostingList{Splits: []uint64{1, 100}}, nil)
	root.Key, root.Version = f.key, 20
	f.write(t, []*bpb.KV{kv, root})
	opt := ListOptions{ReadTs: 30, Intersect: &pb.List{Uids: []uint64{3, 100}}}
	got, err := old.Uids(opt)
	require.NoError(t, err)
	require.Equal(t, []uint64{3, 100}, got.Uids)
	current := f.read(t, 20, []uint64{2, 3})
	got, err = current.Uids(opt)
	require.NoError(t, err)
	require.Equal(t, []uint64{3}, got.Uids)
}

func TestSplitIndexBlockBoundaries(t *testing.T) {
	setSplitIndexIntersection(t, true)
	l := oddSplitIndex(t, 2, 2049)
	// With 256 odd UIDs per block, 511 ends the first block and 513
	// starts the next one. The second split starts at 4099.
	out, err := l.Uids(ListOptions{
		ReadTs: 10, AfterUid: 510, Intersect: &pb.List{Uids: []uint64{511, 512, 513, 4097, 4099}},
	})
	require.NoError(t, err)
	require.Equal(t, []uint64{511, 513, 4097, 4099}, out.Uids)
}

func TestSplitIndexDuplicateCandidates(t *testing.T) {
	setSplitIndexIntersection(t, true)
	l := oddSplitIndex(t, 2, 2049)
	// Each full block holds 256 odd UIDs. 511 ends a block, 4097 ends
	// the first split, and 4099 starts the next one.
	for _, tc := range []struct {
		name     string
		after    uint64
		in, want []uint64
	}{
		{"within block", 0, []uint64{3, 3, 4, 4, 5}, []uint64{3, 5}},
		{"block end", 0, []uint64{511, 511, 511}, []uint64{511}},
		{"adjacent blocks", 0, []uint64{511, 511, 512, 512, 513, 513}, []uint64{511, 513}},
		{"skip blocks", 0, []uint64{511, 511, 3585, 3585}, []uint64{511, 3585}},
		{"split boundary", 0, []uint64{4097, 4097, 4099, 4099}, []uint64{4097, 4099}},
		{"cursor", 511, []uint64{511, 511, 513, 513}, []uint64{513}},
		{"all excluded", 4099, []uint64{4097, 4099, 4099}, nil},
		{"all misses", 0, []uint64{512, 512, 514, 514}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := &pb.List{Uids: slices.Clone(tc.in)}
			opt := ListOptions{ReadTs: 10, AfterUid: tc.after, Intersect: in}
			out, err := l.Uids(opt)
			require.NoError(t, err)
			require.True(t, slices.Equal(tc.want, out.Uids), "want %v, got %v", tc.want, out.Uids)
			require.Equal(t, tc.in, in.Uids)
		})
	}
}

func TestSplitIndexGuards(t *testing.T) {
	l := oddSplitIndex(t, 2, 1024)
	l.RLock()
	defer l.RUnlock()
	opt := ListOptions{ReadTs: 10, Intersect: &pb.List{Uids: []uint64{2, 7, 513}}}
	require.True(t, l.canIntersectIndexSplits(opt, false))
	require.False(t, l.canIntersectIndexSplits(opt, true))
	opt.Intersect.Uids = []uint64{511, 511, 513}
	require.True(t, l.canIntersectIndexSplits(opt, false))
	opt.Intersect.Uids = []uint64{7, math.MaxUint64}
	require.False(t, l.canIntersectIndexSplits(opt, false))
}

func TestSplitIndexIntersectionAgainstReference(t *testing.T) {
	const width = 2049
	const parts = 6
	l := oddSplitIndex(t, parts, width)
	setSplitIndexIntersection(t, false)
	rng := rand.New(rand.NewSource(11))
	for i := 0; i < 100; i++ {
		var candidates, want []uint64
		after := uint64(rng.Intn(parts * width * 2))
		for j := 0; j < []int{0, 1, 10, 200, 6000, 32000}[i%6]; j++ {
			candidates = append(candidates, uint64(1+rng.Intn(parts*width*2+1000)))
		}
		slices.Sort(candidates)
		// Keep duplicates in the input and compute the expected set independently.
		for i, uid := range candidates {
			if i > 0 && uid == candidates[i-1] {
				continue
			}
			if uid > after && uid%2 == 1 && uid < parts*width*2 {
				want = append(want, uid)
			}
		}
		for _, enabled := range []bool{false, true} {
			x.Config.EnableSplitIndexIntersection = enabled
			in := &pb.List{Uids: slices.Clone(candidates)}
			out, err := l.Uids(ListOptions{ReadTs: 20, AfterUid: after, Intersect: in})
			require.NoError(t, err)
			require.True(t, slices.Equal(want, out.Uids),
				"case %d, enabled %t, after %d: wanted %d UIDs, got %d", i, enabled, after, len(want), len(out.Uids))
			require.Equal(t, candidates, in.Uids)
		}
	}
}

func BenchmarkSplitIndexIntersection(b *testing.B) {
	const width, parts = 125000, 8
	l := oddSplitIndex(b, parts, width)
	for _, tc := range []struct {
		name               string
		count, first, step int
	}{
		{"spread", 128, 1, 15747},
		{"outer", 128, 1, 15747},
		{"repeated", 128, 511, 15360},
		{"clustered", 128, 1, 17},
		{"dense", 500000, 1, 4},
		{"empty", 0, 0, 0},
		{"pastEnd", 100000, parts*width*2 + 1, 1},
		{"allMiss", 60000, 2, 32},
	} {
		b.Run(tc.name, func(b *testing.B) {
			candidates := make([]uint64, 0, tc.count)
			var want []uint64
			for j := range tc.count {
				uid := uint64(tc.first + j*tc.step)
				// Match the spread case's endpoints and hit count, but put
				// half the candidates in each of the two outermost parts.
				if tc.name == "outer" {
					const stride = 3901
					if j < tc.count/2 {
						uid = uint64(tc.first + j*stride)
					} else {
						last := tc.first + (tc.count-1)*tc.step
						uid = uint64(last - (tc.count-1-j)*stride)
					}
				}
				candidates = append(candidates, uid)
				if tc.name == "repeated" {
					candidates = append(candidates, uid)
				}
				if uid%2 == 1 && uid < parts*width*2 {
					want = append(want, uid)
				}
			}
			opt := ListOptions{ReadTs: 20, Intersect: &pb.List{Uids: candidates}}
			for _, mode := range []string{"off", "on"} {
				b.Run(mode, func(b *testing.B) {
					setSplitIndexIntersection(b, mode == "on")
					// Verify the ordered result before timing the intersection.
					got, err := l.Uids(opt)
					require.NoError(b, err)
					require.True(b, slices.Equal(want, got.GetUids()), "unexpected UID intersection")
					b.ReportAllocs()
					for b.Loop() {
						out, err := l.Uids(opt)
						if err != nil || len(out.GetUids()) != len(want) {
							b.Fatalf("want %d, got %d (%v)", len(want), len(out.GetUids()), err)
						}
					}
				})
			}
		})
	}
}
