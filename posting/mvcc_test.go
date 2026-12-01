/*
 * SPDX-FileCopyrightText: © 2017-2026 Istari Digital, Inc.
 * SPDX-License-Identifier: Apache-2.0
 */

package posting

import (
	"context"
	"math"
	"math/rand"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/dgraph-io/badger/v4"
	bpb "github.com/dgraph-io/badger/v4/pb"
	"github.com/dgraph-io/dgraph/v25/codec"
	"github.com/dgraph-io/dgraph/v25/protos/pb"
	"github.com/dgraph-io/dgraph/v25/schema"
	"github.com/dgraph-io/dgraph/v25/x"
	"github.com/dgraph-io/ristretto/v2/z"
)

func TestIncrRollupGetsCancelledQuickly(t *testing.T) {
	attr := x.AttrInRootNamespace("rollup")
	key := x.DataKey(attr, 1)
	closer = z.NewCloser(1)

	writer := NewTxnWriter(pstore)

	incrRollup := &incrRollupi{
		getNewTs: func(b bool) uint64 {
			return 100
		},
		closer: closer,
	}

	finished := make(chan struct{})

	go func() {
		require.Error(t, incrRollup.rollUpKey(writer, key))
		finished <- struct{}{}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	closer.Signal()

	select {
	case <-ctx.Done():
		t.Fatalf("Cancelling rollup took more than 1 second")
	case <-finished:
	}
}

func TestCacheAfterDeltaUpdateRecieved(t *testing.T) {
	attr := x.AttrInRootNamespace("cache")
	key := x.IndexKey(attr, "temp")

	// Create a delta from 5->15. Mimick how a follower recieves a delta.
	p := new(pb.PostingList)
	p.Postings = []*pb.Posting{{
		Uid:      1,
		StartTs:  5,
		CommitTs: 15,
		Op:       1,
	}}
	delta, err := proto.Marshal(p)
	require.NoError(t, err)

	// Write delta to disk and call update
	txn := Oracle().RegisterStartTs(5)
	txn.cache.deltas[string(key)] = delta

	writer := NewTxnWriter(pstore)
	require.NoError(t, txn.CommitToDisk(writer, 15))
	require.NoError(t, writer.Flush())

	txn.UpdateCachedKeys(15)

	// Read key at timestamp 10. Make sure cache is not updated by this, as there is a later read.
	l, err := GetNoStore(key, 10)
	require.NoError(t, err)
	require.Equal(t, l.mutationMap.listLen(10), 0)

	// Read at 20 should show the value
	l1, err := GetNoStore(key, 20)
	require.NoError(t, err)
	require.Equal(t, l1.mutationMap.listLen(20), 1)
}

func BenchmarkTestCache(b *testing.B) {
	dir, err := os.MkdirTemp("", "storetest_")
	x.Panic(err)
	defer os.RemoveAll(dir)

	ps, err = badger.OpenManaged(badger.DefaultOptions(dir))
	x.Panic(err)
	Init(ps, 10000000, true)
	schema.Init(ps)

	attr := x.AttrInRootNamespace("cache")
	keys := make([][]byte, 0)
	N := uint64(10000)
	NInt := 10000
	txn := Oracle().RegisterStartTs(1)

	for i := uint64(1); i < N; i++ {
		key := x.DataKey(attr, i)
		keys = append(keys, key)
		edge := &pb.DirectedEdge{
			ValueId: 2,
			Attr:    attr,
			Entity:  1,
			Op:      pb.DirectedEdge_SET,
		}
		l, _ := GetNoStore(key, 1)
		// No index entries added here as we do not call AddMutationWithIndex.
		txn.cache.SetIfAbsent(string(l.key), l)
		err := l.addMutation(context.Background(), txn, edge)
		if err != nil {
			panic(err)
		}
	}
	txn.Update()
	writer := NewTxnWriter(pstore)
	err = txn.CommitToDisk(writer, 2)
	if err != nil {
		panic(err)
	}
	writer.Flush()

	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			key := keys[rand.Intn(NInt-1)]
			_, err = getNew(key, pstore, math.MaxUint64, false)
			if err != nil {
				panic(err)
			}
		}
	})
}

func TestRollupTimestamp(t *testing.T) {
	attr := x.AttrInRootNamespace("rollup")
	key := x.DataKey(attr, 1)
	// 3 Delta commits.
	addEdgeToUID(t, attr, 1, 2, 1, 2)
	addEdgeToUID(t, attr, 1, 3, 3, 4)
	addEdgeToUID(t, attr, 1, 4, 5, 6)

	l, err := GetNoStore(key, math.MaxUint64)
	require.NoError(t, err)

	uidList, err := l.Uids(ListOptions{ReadTs: 7})
	require.NoError(t, err)
	require.Equal(t, 3, len(uidList.Uids))

	edge := &pb.DirectedEdge{
		Entity: 1,
		Attr:   attr,

		Value: []byte(x.Star),
		Op:    pb.DirectedEdge_DEL,
	}
	l.mutationMap.setTs(9)
	addMutation(t, l, edge, Del, 9, 10, false)

	nl, err := getNew(key, pstore, math.MaxUint64, false)
	require.NoError(t, err)

	uidList, err = nl.Uids(ListOptions{ReadTs: 11})
	require.NoError(t, err)
	require.Equal(t, 0, len(uidList.Uids))

	// Now check that we don't lost the highest version during a rollup operation, despite the STAR
	// delete marker being the most recent update.
	kvs, err := nl.Rollup(nil, math.MaxUint64)
	require.NoError(t, err)
	require.Equal(t, uint64(10), kvs[0].Version)
}

// TestCacheStaleWhenMaxTsLessThanReadTs tests that readFromCache
// returns nil (cache miss) when cacheMaxTs < readTs, forcing a disk read.
// Issue #9597: Without the maxTs >= readTs check, stale cache data is returned.
func TestCacheStaleWhenMaxTsLessThanReadTs(t *testing.T) {
	require.NoError(t, pstore.DropAll())

	// Re-initialize MemoryLayer with cache enabled (10MB) for this test
	// The default test setup uses cache size 0 which disables caching
	origMemLayer := MemLayerInstance
	MemLayerInstance = initMemoryLayer(10<<20, false)
	t.Cleanup(func() {
		MemLayerInstance = origMemLayer
	})

	attr := x.AttrInRootNamespace("issue9597")
	key := x.IndexKey(attr, "test")

	// Step 1: Write UID 1 at commitTs=10 and populate cache via UpdateCachedKeys
	p1 := new(pb.PostingList)
	p1.Postings = []*pb.Posting{{
		Uid:      1,
		StartTs:  5,
		CommitTs: 10,
		Op:       1,
	}}
	delta1, err := proto.Marshal(p1)
	require.NoError(t, err)

	txn1 := Oracle().RegisterStartTs(5)
	txn1.cache.deltas[string(key)] = delta1

	writer1 := NewTxnWriter(pstore)
	require.NoError(t, txn1.CommitToDisk(writer1, 10))
	require.NoError(t, writer1.Flush())

	// Read at ts=10 to populate the cache (this triggers saveInCache in ReadData)
	l1, err := GetNoStore(key, 10)
	require.NoError(t, err)
	require.Equal(t, 1, l1.mutationMap.listLen(10))

	// Wait for ristretto to process the cache set
	MemLayerInstance.wait()

	// Verify cache is populated
	cacheItem, cacheOk := MemLayerInstance.cache.get(key)
	require.True(t, cacheOk, "Cache should have entry after first read")
	require.NotNil(t, cacheItem.list)
	cacheMaxTsBefore := cacheItem.list.maxTs

	// Step 2: Write UID 2 at commitTs=20 to disk, but DON'T call UpdateCachedKeys
	// This simulates the race where disk has newer data than cache
	p2 := new(pb.PostingList)
	p2.Postings = []*pb.Posting{{
		Uid:      2,
		StartTs:  15,
		CommitTs: 20,
		Op:       1,
	}}
	delta2, err := proto.Marshal(p2)
	require.NoError(t, err)

	txn2 := Oracle().RegisterStartTs(15)
	txn2.cache.deltas[string(key)] = delta2

	writer2 := NewTxnWriter(pstore)
	require.NoError(t, txn2.CommitToDisk(writer2, 20))
	require.NoError(t, writer2.Flush())
	// NOTE: We intentionally skip UpdateCachedKeys to keep cache stale

	// Verify cache is still stale (maxTs unchanged)
	cacheItem2, _ := MemLayerInstance.cache.get(key)
	require.Equal(t, cacheMaxTsBefore, cacheItem2.list.maxTs, "Cache should still be stale")

	// Step 3: Read at readTs=25 (greater than cache maxTs)
	// With the fix: cache miss (maxTs < readTs), reads from disk, gets both UIDs
	// Without fix: cache hit (minTs <= readTs), returns stale data without UID 2
	l2, err := GetNoStore(key, 25)
	require.NoError(t, err)

	uidList, err := l2.Uids(ListOptions{ReadTs: 25})
	require.NoError(t, err)

	// Should see UID 2 (from disk read)
	hasUid2 := slices.Contains(uidList.Uids, 2)
	if !hasUid2 {
		t.Fatalf("Expected UID 2 in result, got UIDs: %v", uidList.Uids)
	}
	require.True(t, hasUid2, "UID 2 missing - cache returned stale data (maxTs < readTs)")
}

func TestReadUidsHonorsPostingListCache(t *testing.T) {
	require.NoError(t, pstore.DropAll())
	useMemoryLayer(t, 0)

	attr := x.AttrInRootNamespace("readUidsCache")
	key := x.DataKey(attr, 1)
	addEdgeToUID(t, attr, 1, 2, 1, 2)
	addEdgeToUID(t, attr, 1, 3, 3, 4)

	l, err := getNew(key, pstore, math.MaxUint64, true)
	require.NoError(t, err)
	require.False(t, l.mutationMap.isUidsCalculated,
		"readUids should not materialize UIDs when posting-list cache is disabled")

	useMemoryLayer(t, 10<<20)
	l, err = getNew(key, pstore, math.MaxUint64, true)
	require.NoError(t, err)
	require.True(t, l.mutationMap.isUidsCalculated,
		"readUids should still warm calculated UIDs when posting-list cache is enabled")
}

func TestReadUidsWarmsCachedPostingList(t *testing.T) {
	require.NoError(t, pstore.DropAll())
	useMemoryLayer(t, 10<<20)

	attr := x.AttrInRootNamespace("readUidsCacheHit")
	key := x.DataKey(attr, 1)
	addEdgeToUID(t, attr, 1, 2, 1, 2)
	addEdgeToUID(t, attr, 1, 3, 3, 4)

	l, err := getNew(key, pstore, math.MaxUint64, false)
	require.NoError(t, err)
	require.False(t, l.mutationMap.isUidsCalculated)
	MemLayerInstance.wait()

	cacheItem, ok := MemLayerInstance.cache.get(key)
	require.True(t, ok)
	require.False(t, cacheItem.list.mutationMap.isUidsCalculated)
	readTs := cacheItem.list.maxTs
	cacheSizeBefore := cacheItem.list.ApproximateSize()
	remainingCostBefore := MemLayerInstance.cache.data.RemainingCost()

	l, err = getNew(key, pstore, readTs, true)
	require.NoError(t, err)
	require.True(t, l.mutationMap.isUidsCalculated)
	MemLayerInstance.wait()

	cacheItem, ok = MemLayerInstance.cache.get(key)
	require.True(t, ok)
	require.True(t, cacheItem.list.mutationMap.isUidsCalculated)
	cacheSizeAfter := cacheItem.list.ApproximateSize()
	require.Greater(t, cacheSizeAfter, cacheSizeBefore)
	require.Equal(t, int64(cacheSizeAfter-cacheSizeBefore),
		remainingCostBefore-MemLayerInstance.cache.data.RemainingCost())
}

// cacheUidList publishes a posting list of uidCount refs under key and returns its cached entry.
func cacheUidList(t *testing.T, key []byte, uidCount uint64) *CachePL {
	encoder := codec.Encoder{BlockSize: 256}
	for uid := uint64(1); uid <= uidCount; uid++ {
		encoder.Add(uid)
	}
	pack := encoder.Done()
	t.Cleanup(func() {
		codec.FreePack(pack)
	})

	MemLayerInstance.saveInCache(key, &List{
		key:         key,
		plist:       &pb.PostingList{Pack: pack},
		mutationMap: newMutableLayer(),
		minTs:       1,
		maxTs:       1,
	})
	MemLayerInstance.wait()

	cacheItem, ok := MemLayerInstance.cache.get(key)
	require.True(t, ok)
	return cacheItem
}

// useMemoryLayer swaps in a posting-list cache of the given size for the duration of the test.
func useMemoryLayer(t *testing.T, cacheSize int64) {
	orig := MemLayerInstance
	MemLayerInstance = initMemoryLayer(cacheSize, false)
	t.Cleanup(func() {
		MemLayerInstance = orig
	})
}

func TestReadUidsWarmsCachedPostingListConcurrently(t *testing.T) {
	require.NoError(t, pstore.DropAll())
	useMemoryLayer(t, 10<<20)

	const uidCount = 4096
	key := x.DataKey(x.AttrInRootNamespace("readUidsConcurrentCacheHit"), 1)
	cacheUidList(t, key, uidCount)

	const readers = 32
	start := make(chan struct{})
	type readResult struct {
		list *List
		err  error
	}
	results := make(chan readResult, readers)
	for range readers {
		go func() {
			<-start
			l, err := getNew(key, pstore, 1, true)
			results <- readResult{list: l, err: err}
		}()
	}
	close(start)

	// Drain every reader before asserting, so that a failure cannot run the cleanup that restores
	// MemLayerInstance while readers are still using it.
	collected := make([]readResult, 0, readers)
	for range readers {
		collected = append(collected, <-results)
	}

	// Only one reader materializes the uids; the rest are served an unwarmed copy. Every one of them
	// has to return the same answer either way.
	for _, result := range collected {
		require.NoError(t, result.err)
		uids, err := result.list.Uids(ListOptions{ReadTs: 1})
		require.NoError(t, err)
		require.Len(t, uids.Uids, uidCount)
	}

	MemLayerInstance.wait()
	cacheItem, ok := MemLayerInstance.cache.get(key)
	require.True(t, ok)
	require.True(t, cacheItem.list.canUseCalculatedUids(1))
	require.Len(t, cacheItem.list.mutationMap.calculatedUids, uidCount)
}

func TestWarmCachedUidsWalksWithoutTheCachedListsWriteLock(t *testing.T) {
	require.NoError(t, pstore.DropAll())
	useMemoryLayer(t, 10<<20)

	const uidCount = 4096
	key := x.DataKey(x.AttrInRootNamespace("readUidsWarmWithoutWriteLock"), 1)
	cacheItem := cacheUidList(t, key, uidCount)
	cached := cacheItem.list

	cached.RLock()
	lCopy := copyList(cached)
	cached.RUnlock()

	warmed := make(chan struct{})
	go func() {
		defer close(warmed)
		MemLayerInstance.warmCachedUids(key, cacheItem, lCopy)
	}()

	func() {
		// Hold the published list's read lock for the whole walk. A warm that took its write lock
		// would deadlock here, and would also shut out every other reader, because Go's RWMutex stops
		// admitting readers once a writer is queued. The commit path takes that same write lock from
		// the serial Raft apply loop, so the walk has to stay off it.
		cached.RLock()
		defer cached.RUnlock()

		require.Eventually(t, func() bool {
			lCopy.RLock()
			defer lCopy.RUnlock()
			return lCopy.mutationMap.isUidsCalculated
		}, 30*time.Second, time.Millisecond,
			"materializing calculated UIDs blocked on the published list's write lock")
	}()

	<-warmed

	// The handover is the only part that needs the write lock, and it hands over the same slice.
	// require.Same rather than require.Equal: Equal follows both pointers and compares the uids
	// they address, so it passes for two distinct arrays that happen to start with the same uid.
	require.True(t, cached.canUseCalculatedUids(1))
	require.Len(t, cached.mutationMap.calculatedUids, uidCount)
	require.Same(t, &lCopy.mutationMap.calculatedUids[0], &cached.mutationMap.calculatedUids[0])
}

func TestReadUidsDoesNotWaitForAnInFlightWarm(t *testing.T) {
	require.NoError(t, pstore.DropAll())
	useMemoryLayer(t, 10<<20)

	const uidCount = 512
	key := x.DataKey(x.AttrInRootNamespace("readUidsInFlightWarm"), 1)
	cacheItem := cacheUidList(t, key, uidCount)

	// Stand in for another reader's warm that is still walking the list.
	require.True(t, cacheItem.list.tryStartUidWarm())
	t.Cleanup(cacheItem.list.finishUidWarm)

	l, err := getNew(key, pstore, 1, true)
	require.NoError(t, err)
	require.False(t, l.canUseCalculatedUids(1),
		"a reader that loses the warm election should be served an unwarmed copy instead of waiting")

	// Unwarmed is still correct: the reader walks the list as it did before the optimization.
	uids, err := l.Uids(ListOptions{ReadTs: 1})
	require.NoError(t, err)
	require.Len(t, uids.Uids, uidCount)
}

func TestWarmCachedUidsGivesUpAfterAFailedWalk(t *testing.T) {
	require.NoError(t, pstore.DropAll())
	useMemoryLayer(t, 10<<20)

	key := x.DataKey(x.AttrInRootNamespace("readUidsWarmFailure"), 1)

	// A list that claims a split which was never written, so every walk of it fails on the Badger
	// read for that part. This is the shape of the failure the give-up exists for.
	MemLayerInstance.saveInCache(key, &List{
		key:         key,
		plist:       &pb.PostingList{Splits: []uint64{1}},
		mutationMap: newMutableLayer(),
		minTs:       1,
		maxTs:       1,
	})
	MemLayerInstance.wait()

	cacheItem, ok := MemLayerInstance.cache.get(key)
	require.True(t, ok)
	cached := cacheItem.list

	// The read still succeeds, unmaterialized, and the failure is not reported to the caller.
	l, err := getNew(key, pstore, 1, true)
	require.NoError(t, err)
	require.False(t, l.canUseCalculatedUids(1))
	require.Equal(t, uidWarmAbandoned, cached.uidWarmState.Load(),
		"a failed walk should give up on the entry instead of leaving it open to retries")

	// A later reader neither retries the walk nor wins an election, so the cost is paid once for
	// the entry rather than once per read.
	require.False(t, cached.tryStartUidWarm())
	l, err = getNew(key, pstore, 1, true)
	require.NoError(t, err)
	require.False(t, l.canUseCalculatedUids(1))
	require.Equal(t, uidWarmAbandoned, cached.uidWarmState.Load())

	// Giving up is per List, so a fresh entry for the same key starts willing to try again.
	replacement := cacheUidList(t, key, 8)
	require.Equal(t, uidWarmIdle, replacement.list.uidWarmState.Load())
}

func TestCommitLetsAnAbandonedWarmTryAgain(t *testing.T) {
	l := &List{key: x.DataKey(x.AttrInRootNamespace("abandonedWarmReset"), 1), mutationMap: newMutableLayer()}

	require.True(t, l.tryStartUidWarm())
	l.abandonUidWarm()
	require.False(t, l.tryStartUidWarm())

	// A commit applies in place on the cached list, because remove-on-update defaults to false, so
	// the give-up has to lift here or a single failure would stick for the life of the entry.
	l.setMutationAfterCommit(5, 10, &pb.PostingList{
		Postings: []*pb.Posting{{Uid: 2, PostingType: pb.Posting_REF, Op: Set}},
	}, true)

	require.Equal(t, uidWarmIdle, l.uidWarmState.Load(),
		"a commit changes the list, so a warm that failed against the old state should get another try")
	require.True(t, l.tryStartUidWarm())
}

func TestFinishUidWarmLeavesAnAbandonedListAlone(t *testing.T) {
	l := &List{mutationMap: newMutableLayer()}

	require.True(t, l.tryStartUidWarm())
	l.abandonUidWarm()
	// finishUidWarm is deferred on the same path that abandons, so it must not reopen the list.
	l.finishUidWarm()
	require.Equal(t, uidWarmAbandoned, l.uidWarmState.Load())
	require.False(t, l.tryStartUidWarm())

	other := &List{mutationMap: newMutableLayer()}
	require.True(t, other.tryStartUidWarm())
	other.finishUidWarm()
	require.Equal(t, uidWarmIdle, other.uidWarmState.Load())
	require.True(t, other.tryStartUidWarm())
}

func TestPublishCalculatedUidsDropsAStaleWalk(t *testing.T) {
	l := &List{mutationMap: newMutableLayer()}
	l.mutationMap.committedUidsTime = 7

	// A commit landed while the copy was being walked, so the result describes an older snapshot.
	require.False(t, l.publishCalculatedUids(5, []uint64{1, 2}))
	require.False(t, l.mutationMap.isUidsCalculated)
	require.Empty(t, l.mutationMap.calculatedUids)

	require.True(t, l.publishCalculatedUids(7, []uint64{1, 2}))
	require.True(t, l.mutationMap.isUidsCalculated)
	require.Equal(t, []uint64{1, 2}, l.mutationMap.calculatedUids)

	// An already warmed list is left alone.
	require.False(t, l.publishCalculatedUids(7, []uint64{3}))
	require.Equal(t, []uint64{1, 2}, l.mutationMap.calculatedUids)
}

func TestResetIfCurrentLeavesADroppedEntryOut(t *testing.T) {
	require.NoError(t, pstore.DropAll())
	useMemoryLayer(t, 10<<20)

	key := x.DataKey(x.AttrInRootNamespace("resetIfCurrent"), 1)
	cacheItem := cacheUidList(t, key, 8)

	require.True(t, MemLayerInstance.resetIfCurrent(key, cacheItem))
	MemLayerInstance.wait()
	_, ok := MemLayerInstance.cache.get(key)
	require.True(t, ok)

	// A rollup drops the entry while the warm is still running. Re-setting it would resurrect it.
	MemLayerInstance.del(key)
	MemLayerInstance.wait()
	require.False(t, MemLayerInstance.resetIfCurrent(key, cacheItem))
	MemLayerInstance.wait()
	_, ok = MemLayerInstance.cache.get(key)
	require.False(t, ok, "a dropped cache entry should stay dropped")

	// Same for an entry that was replaced by a newer read of the key.
	replacement := cacheUidList(t, key, 16)
	require.NotSame(t, cacheItem, replacement)
	require.False(t, MemLayerInstance.resetIfCurrent(key, cacheItem))
	MemLayerInstance.wait()
	current, ok := MemLayerInstance.cache.get(key)
	require.True(t, ok)
	require.Same(t, replacement, current)
}

func TestPostingListRead(t *testing.T) {
	attr := x.AttrInRootNamespace("emptypl")
	key := x.DataKey(attr, 1)

	assertLength := func(readTs, sz int) {
		nl, err := getNew(key, pstore, math.MaxUint64, false)
		require.NoError(t, err)
		uidList, err := nl.Uids(ListOptions{ReadTs: uint64(readTs)})
		require.NoError(t, err)
		require.Equal(t, sz, len(uidList.Uids))
	}

	addEdgeToUID(t, attr, 1, 2, 1, 2)
	addEdgeToUID(t, attr, 1, 3, 3, 4)

	writer := NewTxnWriter(pstore)
	require.NoError(t, writer.SetAt(key, []byte{}, BitEmptyPosting, 6))
	require.NoError(t, writer.Flush())
	// Delete the key from cache as we have just updated it
	MemLayerInstance.del(key)
	assertLength(7, 0)

	addEdgeToUID(t, attr, 1, 4, 7, 8)
	assertLength(9, 1)

	var empty pb.PostingList
	data, err := proto.Marshal(&empty)
	require.NoError(t, err)

	writer = NewTxnWriter(pstore)
	require.NoError(t, writer.SetAt(key, data, BitCompletePosting, 10))
	require.NoError(t, writer.Flush())
	MemLayerInstance.del(key)
	assertLength(10, 0)

	addEdgeToUID(t, attr, 1, 5, 11, 12)
	addEdgeToUID(t, attr, 1, 6, 13, 14)
	addEdgeToUID(t, attr, 1, 7, 15, 16)
	assertLength(17, 3)
}

// uidsAt reads the uid list of key the way a query does.
func uidsAt(t *testing.T, key []byte, readTs uint64) []uint64 {
	t.Helper()
	pl, err := NoCache(readTs).GetUids(key)
	require.NoError(t, err)
	uids, err := pl.Uids(ListOptions{ReadTs: readTs})
	require.NoError(t, err)
	return uids.Uids
}

// rollUpKey rolls key up at rollupTs, writes the result to pstore and returns it.
func rollUpKey(t *testing.T, key []byte, rollupTs uint64) *bpb.KV {
	t.Helper()
	l, err := GetNoStore(key, rollupTs)
	require.NoError(t, err)
	kvs, err := l.Rollup(nil, rollupTs)
	require.NoError(t, err)
	require.Len(t, kvs, 1)
	RemoveCacheFor(key)
	writer := NewTxnWriter(pstore)
	require.NoError(t, writer.Write(&bpb.KVList{Kv: kvs}))
	require.NoError(t, writer.Flush())
	return kvs[0]
}

// addDeleteAllToUID commits <src> <attr> * . through Txn.UpdateCachedKeys, like a real commit.
func addDeleteAllToUID(t *testing.T, attr string, src uint64, startTs, commitTs uint64) {
	t.Helper()
	edge := &pb.DirectedEdge{
		Attr:   attr,
		Entity: src,
		Value:  []byte(x.Star),
		Op:     pb.DirectedEdge_DEL,
	}
	l, err := GetNoStore(x.DataKey(attr, src), startTs)
	require.NoError(t, err)
	addMutation(t, l, edge, Del, startTs, commitTs, false)
}

// A read at snapshot S must not see a delete committed at C > S after rollup has rewritten the
// emptied key as a BitEmptyPosting at C+1. That needs ReadPostingList to set minTs for the marker.
func TestReadAtSnapshotAfterEmptyRollup(t *testing.T) {
	useMemoryLayer(t, 10<<20) // TestMain runs without the posting list cache.
	require.NoError(t, pstore.DropAll())
	attr := x.AttrInRootNamespace("emptyRollupSnapshot")
	key := x.DataKey(attr, 1)

	const (
		addTs      = 2
		snapshotTs = 3
		delTs      = 5
		rollupTs   = 10
	)

	addEdgeToUID(t, attr, 1, 2, addTs-1, addTs)
	addDelEdgeToUID(t, attr, 1, 2, delTs-1, delTs)
	require.Equal(t, []uint64{2}, uidsAt(t, key, snapshotTs))

	kv := rollUpKey(t, key, rollupTs)
	require.Equal(t, []byte{BitEmptyPosting}, kv.UserMeta)
	require.Equal(t, uint64(delTs+1), kv.Version)

	require.Equal(t, []uint64{2}, uidsAt(t, key, snapshotTs))
	require.Empty(t, uidsAt(t, key, delTs))
}

// After a restart the Raft log replays commits that are already part of the rolled-up version.
// Folding such a commit into the cached list puts a delta below minTs into it: a delete-all there
// makes every read of the entry fail in pIterator.seek, and a single-edge delete silently hides the
// edge a later commit re-added. updateItemInCache must drop the entry.
func TestReplayedCommitBelowMinTsKeepsCachedListReadable(t *testing.T) {
	const (
		addTs    = 2
		delTs    = 5
		readdTs  = 7
		rollupTs = 10
	)

	for _, tc := range []struct {
		name     string
		delAll   bool   // delete-all, else a single-edge delete of uid 2
		readdUID uint64 // 0 = no edge added after the delete
		wantMeta byte
		wantVer  uint64
		want     []uint64
	}{
		{name: "empty", delAll: true, wantMeta: BitEmptyPosting, wantVer: delTs + 1},
		{name: "complete", delAll: true, readdUID: 3, wantMeta: BitCompletePosting,
			wantVer: readdTs + 1, want: []uint64{3}},
		// A replayed single-edge delete does not fail the read; without the guard it
		// silently hides the edge that a later commit re-added.
		{name: "edge", readdUID: 2, wantMeta: BitCompletePosting,
			wantVer: readdTs + 1, want: []uint64{2}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			useMemoryLayer(t, 10<<20)
			require.NoError(t, pstore.DropAll())
			attr := x.AttrInRootNamespace("replayBelowMinTs" + tc.name)
			key := x.DataKey(attr, 1)

			del := func() {
				if tc.delAll {
					addDeleteAllToUID(t, attr, 1, delTs-1, delTs)
				} else {
					addDelEdgeToUID(t, attr, 1, 2, delTs-1, delTs)
				}
			}
			addEdgeToUID(t, attr, 1, 2, addTs-1, addTs)
			del()
			if tc.readdUID != 0 {
				addEdgeToUID(t, attr, 1, tc.readdUID, readdTs-1, readdTs)
			}

			kv := rollUpKey(t, key, rollupTs)
			require.Equal(t, []byte{tc.wantMeta}, kv.UserMeta)
			require.Equal(t, tc.wantVer, kv.Version)

			// A cache entry serves minTs <= readTs <= maxTs; the rollup's version is both.
			readTs := kv.Version
			require.ElementsMatch(t, tc.want, uidsAt(t, key, readTs))

			// Replay the delete with its original start and commit ts.
			del()
			require.ElementsMatch(t, tc.want, uidsAt(t, key, readTs))
		})
	}
}

// Backup reads every key at math.MaxUint64 and versions it with the list's rollup timestamp,
// which for an emptied key is its minTs. Without minTs the marker backs up at version 0 and
// loses to the older, non-empty version when a full and an incremental backup are restored.
func TestBackupVersionAfterEmptyRollup(t *testing.T) {
	require.NoError(t, pstore.DropAll())
	attr := x.AttrInRootNamespace("emptyRollupBackup")
	key := x.DataKey(attr, 1)
	const (
		addTs    = 2
		delTs    = 5
		rollupTs = 10
	)

	addEdgeToUID(t, attr, 1, 2, addTs-1, addTs)
	addDelEdgeToUID(t, attr, 1, 2, delTs-1, delTs)
	kv := rollUpKey(t, key, rollupTs)
	require.Equal(t, []byte{BitEmptyPosting}, kv.UserMeta)

	// The same read worker/backup.go does.
	txn := pstore.NewTransactionAt(math.MaxUint64, false)
	defer txn.Discard()
	itr := txn.NewIterator(badger.IteratorOptions{AllVersions: true})
	defer itr.Close()
	itr.Seek(key)
	require.True(t, itr.Valid())
	l, err := ReadPostingList(slices.Clone(key), itr)
	require.NoError(t, err)

	alloc := z.NewAllocator(1<<10, "test")
	defer alloc.Release()
	buf := z.NewBuffer(1<<10, "test")
	defer func() { require.NoError(t, buf.Release()) }()
	bkv, err := l.ToBackupPostingList(&pb.BackupPostingList{}, alloc, buf)
	require.NoError(t, err)
	require.Equal(t, []byte{BitEmptyPosting}, bkv.UserMeta)
	require.Equal(t, uint64(delTs+1), bkv.Version)
}
