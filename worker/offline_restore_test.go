/*
 * SPDX-FileCopyrightText: © 2017-2026 Istari Digital, Inc.
 * SPDX-License-Identifier: Apache-2.0
 */

package worker

import (
	"context"
	"math"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/dgraph-io/badger/v4"
	"github.com/dgraph-io/badger/v4/options"
	"github.com/dgraph-io/dgo/v250/protos/api"
	"github.com/dgraph-io/dgraph/v25/codec"
	"github.com/dgraph-io/dgraph/v25/posting"
	"github.com/dgraph-io/dgraph/v25/protos/pb"
	"github.com/dgraph-io/dgraph/v25/x"
)

// writeTestBackup writes a full backup of group 1 to backupDir using the production
// BackupProcessor. It stores one value posting for every (namespace, uid) pair under the
// predicate "name" and returns the backup's read timestamp.
func writeTestBackup(t *testing.T, backupDir string, nsUids map[uint64][]uint64) uint64 {
	t.Helper()
	const commitTs, readTs = 5, 10

	db, err := badger.OpenManaged(badger.DefaultOptions(t.TempDir()).WithLogger(nil))
	require.NoError(t, err)
	defer func() { require.NoError(t, db.Close()) }()

	val, err := proto.Marshal(&pb.PostingList{Postings: []*pb.Posting{{
		Uid: 0, Value: []byte("node"), ValType: pb.Posting_STRING, PostingType: pb.Posting_VALUE,
	}}})
	require.NoError(t, err)

	var preds []string
	txn := db.NewTransactionAt(commitTs, true)
	for ns, uids := range nsUids {
		attr := x.NamespaceAttr(ns, "name")
		preds = append(preds, attr)
		for _, uid := range uids {
			key := x.DataKey(attr, uid)
			require.NoError(t, txn.SetEntry(badger.NewEntry(key, val).WithMeta(posting.BitCompletePosting)))
		}
	}
	require.NoError(t, txn.CommitAt(commitTs, nil))

	unixTs := time.Now().UTC().Format("20060102.150405.000")
	req := &pb.BackupRequest{
		ReadTs:      readTs,
		GroupId:     1,
		UnixTs:      unixTs,
		Destination: backupDir,
		Predicates:  preds,
		ForceFull:   true,
	}
	bp := NewBackupProcessor(db, req)
	defer bp.Close()
	_, err = bp.WriteBackup(context.Background())
	require.NoError(t, err)

	m := &Manifest{
		ManifestBase: ManifestBase{
			Type:        "full",
			ReadTs:      readTs,
			BackupId:    "offline-restore-lease",
			BackupNum:   1,
			Version:     x.ManifestVersion,
			Path:        "dgraph." + unixTs,
			Compression: "snappy",
		},
		Groups: map[uint32][]string{1: preds},
	}
	require.NoError(t, bp.CompleteBackup(context.Background(), m))
	return readTs
}

// TestRunOfflineRestoreReportsMaxLease checks that the offline restore (the code path behind
// `dgraph restore`) reports the max UID and namespace present in the backup. `dgraph restore -z`
// uses these values to bump Zero's UID and namespace leases. If they come back as 0, Zero hands
// out UIDs that already belong to restored nodes.
func TestRunOfflineRestoreReportsMaxLease(t *testing.T) {
	oldBadger, oldTmp := x.WorkerConfig.Badger, x.WorkerConfig.TmpDir
	// BackupProcessor sizes its per-thread state from this; it must match the DB's stream goroutines.
	x.WorkerConfig.Badger.NumGoroutines = badger.DefaultOptions("").NumGoroutines
	x.WorkerConfig.TmpDir = t.TempDir()
	defer func() { x.WorkerConfig.Badger, x.WorkerConfig.TmpDir = oldBadger, oldTmp }()

	const maxUid, maxNs = uint64(0x2711), uint64(2)
	nsUids := map[uint64][]uint64{
		x.RootNamespace: {0x1, 0x2, 0x3, maxUid},
		maxNs:           {0x10, 0x11},
	}
	backupDir := filepath.Join(t.TempDir(), "backups")
	readTs := writeTestBackup(t, backupDir, nsUids)

	// Control: the map phase does see the max UID and namespace in the backup.
	mapRes, err := RunMapper(&pb.RestoreRequest{Location: backupDir, GroupId: 1, RestoreTs: 1}, t.TempDir())
	require.NoError(t, err)
	require.Equal(t, maxUid, mapRes.maxUid, "mapper max uid")
	require.Equal(t, maxNs, mapRes.maxNs, "mapper max namespace")

	result := RunOfflineRestore(filepath.Join(t.TempDir(), "p"), backupDir, "", "", nil, options.Snappy, 0)
	require.NoError(t, result.Err)
	require.Equal(t, readTs, result.Version)
	assert.GreaterOrEqual(t, result.MaxLeaseUid, maxUid,
		"offline restore must report the max uid in the backup so Zero's uid lease can be bumped")
	assert.GreaterOrEqual(t, result.MaxLeaseNsId, maxNs,
		"offline restore must report the max namespace in the backup so Zero's ns lease can be bumped")
}

// TestRestoreMaxUidIncludesEdgeTargets verifies that restore's max UID calculation includes
// target UIDs that appear only inside UID-edge posting lists (both plain packed UIDs and faceted
// REF postings), while ignoring sentinel UIDs on VALUE / VALUE_LANG postings.
func TestRestoreMaxUidIncludesEdgeTargets(t *testing.T) {
	oldBadger, oldTmp := x.WorkerConfig.Badger, x.WorkerConfig.TmpDir
	x.WorkerConfig.Badger.NumGoroutines = badger.DefaultOptions("").NumGoroutines
	x.WorkerConfig.TmpDir = t.TempDir()
	defer func() { x.WorkerConfig.Badger, x.WorkerConfig.TmpDir = oldBadger, oldTmp }()

	const (
		commitTs         = 5
		readTs           = 10
		sourceUid        = uint64(0x1)
		packedTargetUid  = uint64(0x5000)
		facetedTargetUid = uint64(0x6000)
	)

	cases := []struct {
		name           string
		packedTargets  []uint64
		facetedTargets []uint64
		wantMaxUid     uint64
	}{
		{
			name:          "plain packed uid edge target",
			packedTargets: []uint64{0x10, packedTargetUid},
			wantMaxUid:    packedTargetUid,
		},
		{
			name:           "faceted ref posting target",
			packedTargets:  []uint64{0x10, packedTargetUid},
			facetedTargets: []uint64{facetedTargetUid},
			wantMaxUid:     facetedTargetUid,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			db, err := badger.OpenManaged(badger.DefaultOptions(t.TempDir()).WithLogger(nil))
			require.NoError(t, err)
			defer func() { require.NoError(t, db.Close()) }()

			nameAttr := x.NamespaceAttr(x.RootNamespace, "name")
			bioAttr := x.NamespaceAttr(x.RootNamespace, "bio")
			friendAttr := x.NamespaceAttr(x.RootNamespace, "friend")
			knowsAttr := x.NamespaceAttr(x.RootNamespace, "knows")
			preds := []string{nameAttr, bioAttr, friendAttr, knowsAttr}

			txn := db.NewTransactionAt(commitTs, true)

			// Scalar VALUE posting with math.MaxUint64 sentinel UID (including in Pack, as
			// rollup encodes every posting's Uid into Pack) must not pollute maxUid.
			valPack := codec.Encode([]uint64{math.MaxUint64}, 256)
			defer codec.FreePack(valPack)
			valBytes, err := proto.Marshal(&pb.PostingList{
				Pack: valPack,
				Postings: []*pb.Posting{{
					Uid: math.MaxUint64, Value: []byte("Alice"), ValType: pb.Posting_STRING, PostingType: pb.Posting_VALUE,
				}},
			})
			require.NoError(t, err)
			require.NoError(t, txn.SetEntry(
				badger.NewEntry(x.DataKey(nameAttr, sourceUid), valBytes).WithMeta(posting.BitCompletePosting)))

			// Language-tagged VALUE_LANG posting with high fingerprint UID (including in Pack)
			// must not pollute maxUid.
			langPack := codec.Encode([]uint64{0xdeadbeefdeadbeef}, 256)
			defer codec.FreePack(langPack)
			langBytes, err := proto.Marshal(&pb.PostingList{
				Pack: langPack,
				Postings: []*pb.Posting{{
					Uid: 0xdeadbeefdeadbeef, Value: []byte("hi"), ValType: pb.Posting_STRING,
					PostingType: pb.Posting_VALUE_LANG, LangTag: []byte("en"),
				}},
			})
			require.NoError(t, err)
			require.NoError(t, txn.SetEntry(
				badger.NewEntry(x.DataKey(bioAttr, sourceUid), langBytes).WithMeta(posting.BitCompletePosting)))

			// Plain UID edges stored in UidPack (target nodes have no predicates of their own).
			pack := codec.Encode(tc.packedTargets, 256)
			defer codec.FreePack(pack)
			edgeBytes, err := proto.Marshal(&pb.PostingList{Pack: pack})
			require.NoError(t, err)
			require.NoError(t, txn.SetEntry(
				badger.NewEntry(x.DataKey(friendAttr, sourceUid), edgeBytes).WithMeta(posting.BitCompletePosting)))

			// Faceted UID edges stored in Postings with PostingType == Posting_REF.
			if len(tc.facetedTargets) > 0 {
				var postings []*pb.Posting
				for _, target := range tc.facetedTargets {
					postings = append(postings, &pb.Posting{
						Uid:         target,
						PostingType: pb.Posting_REF,
						Facets: []*api.Facet{{
							Key:     "since",
							Value:   []byte("2020"),
							ValType: api.Facet_STRING,
						}},
					})
				}
				facetedBytes, err := proto.Marshal(&pb.PostingList{Postings: postings})
				require.NoError(t, err)
				require.NoError(t, txn.SetEntry(
					badger.NewEntry(x.DataKey(knowsAttr, sourceUid), facetedBytes).WithMeta(posting.BitCompletePosting)))
			}

			require.NoError(t, txn.CommitAt(commitTs, nil))

			backupDir := filepath.Join(t.TempDir(), "backups")
			unixTs := time.Now().UTC().Format("20060102.150405.000")
			req := &pb.BackupRequest{
				ReadTs:      readTs,
				GroupId:     1,
				UnixTs:      unixTs,
				Destination: backupDir,
				Predicates:  preds,
				ForceFull:   true,
			}
			bp := NewBackupProcessor(db, req)
			defer bp.Close()
			_, err = bp.WriteBackup(context.Background())
			require.NoError(t, err)

			m := &Manifest{
				ManifestBase: ManifestBase{
					Type:        "full",
					ReadTs:      readTs,
					BackupId:    "edge-target-max-uid",
					BackupNum:   1,
					Version:     x.ManifestVersion,
					Path:        "dgraph." + unixTs,
					Compression: "snappy",
				},
				Groups: map[uint32][]string{1: preds},
			}
			require.NoError(t, bp.CompleteBackup(context.Background(), m))

			mapRes, err := RunMapper(&pb.RestoreRequest{Location: backupDir, GroupId: 1, RestoreTs: 1}, t.TempDir())
			require.NoError(t, err)
			require.Equal(t, tc.wantMaxUid, mapRes.maxUid, "mapper max uid should include edge targets")

			result := RunOfflineRestore(filepath.Join(t.TempDir(), "p"), backupDir, "", "", nil, options.Snappy, 0)
			require.NoError(t, result.Err)
			require.Equal(t, tc.wantMaxUid, result.MaxLeaseUid,
				"offline restore max lease uid should include edge targets")
		})
	}
}

func TestMaxPostingListUidIgnoresSentinels(t *testing.T) {
	// Include scalar/lang fingerprints and math.MaxUint64 inside Pack as rollup does.
	pack := codec.Encode([]uint64{0x10, 0x42, 0xdeadbeefdeadbeef, math.MaxUint64}, 256)
	defer codec.FreePack(pack)

	pl := &pb.PostingList{
		Pack: pack,
		Postings: []*pb.Posting{
			{Uid: math.MaxUint64, Op: posting.Del, Value: []byte(x.Star), PostingType: pb.Posting_REF},
			{Uid: math.MaxUint64, Value: []byte("v"), PostingType: pb.Posting_VALUE},
			{Uid: 0xdeadbeefdeadbeef, Value: []byte("v"), PostingType: pb.Posting_VALUE_LANG},
			{Uid: 0x99, PostingType: pb.Posting_REF},
		},
	}
	require.Equal(t, uint64(0x99), maxPostingListUid(pl))

	// Pure scalar list (all packed UIDs are VALUE / VALUE_LANG fingerprints or math.MaxUint64).
	scalarPack := codec.Encode([]uint64{0x123456789abcdef0, math.MaxUint64}, 256)
	defer codec.FreePack(scalarPack)
	scalarPl := &pb.PostingList{
		Pack: scalarPack,
		Postings: []*pb.Posting{
			{Uid: 0x123456789abcdef0, Value: []byte("tag"), PostingType: pb.Posting_VALUE},
			{Uid: math.MaxUint64, Value: []byte("Alice"), PostingType: pb.Posting_VALUE},
		},
	}
	require.Equal(t, uint64(0), maxPostingListUid(scalarPl))
	require.Equal(t, uint64(0), maxPostingListUid(nil))
}
