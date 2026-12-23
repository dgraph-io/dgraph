/*
 * SPDX-FileCopyrightText: © 2017-2026 Istari Digital, Inc.
 * SPDX-License-Identifier: Apache-2.0
 */

package worker

import (
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/dgraph-io/badger/v4"
	"github.com/dgraph-io/dgraph/v25/codec"
	"github.com/dgraph-io/dgraph/v25/posting"
	"github.com/dgraph-io/dgraph/v25/protos/pb"
	"github.com/dgraph-io/dgraph/v25/x"
)

// Split reads use the posting store, and BackupProcessor needs one buffer per
// Badger stream worker. Tests using these globals must run serially.
func newStreamTestDB(t *testing.T) *badger.DB {
	t.Helper()
	opts := badger.DefaultOptions(t.TempDir()).WithLogger(nil).WithNumGoroutines(2)
	db, err := badger.OpenManaged(opts)
	require.NoError(t, err)

	oldStore, oldNum := pstore, x.WorkerConfig.Badger.NumGoroutines
	pstore, x.WorkerConfig.Badger.NumGoroutines = db, opts.NumGoroutines
	posting.Init(db, 0, false)
	t.Cleanup(func() {
		posting.Cleanup()
		pstore, x.WorkerConfig.Badger.NumGoroutines = oldStore, oldNum
		require.NoError(t, db.Close())
	})
	return db
}

// writeStreamTestPredicate writes a split list and a neighboring ordinary list.
// Pass a nonzero start UID to omit that part while keeping it in the parent.
func writeStreamTestPredicate(t *testing.T, db *badger.DB, attr string, missing uint64) {
	t.Helper()
	writer := posting.NewTxnWriter(db)
	schema, err := proto.Marshal(&pb.SchemaUpdate{Predicate: attr, ValueType: pb.Posting_UID, List: true})
	require.NoError(t, err)
	require.NoError(t, writer.SetAt(x.SchemaKey(attr), schema, posting.BitSchemaPosting, 1))

	put := func(key []byte, pl *pb.PostingList) {
		t.Helper()
		kv := posting.MarshalPostingList(pl, nil)
		codec.FreePack(pl.Pack)
		require.NoError(t, writer.SetAt(key, kv.Value, kv.UserMeta[0], 10))
	}
	key := x.DataKey(attr, 11)
	splits := []uint64{1, 100, 200}
	put(key, &pb.PostingList{Splits: splits})
	for i, uids := range [][]uint64{{2, 3}, {100, 101}, {200, 201}} {
		if splits[i] == missing {
			continue
		}
		part, err := x.SplitKey(key, splits[i])
		require.NoError(t, err)
		put(part, &pb.PostingList{Pack: codec.Encode(uids, 256)})
	}
	put(x.DataKey(attr, 12), &pb.PostingList{Pack: codec.Encode([]uint64{42}, 256)})
	require.NoError(t, writer.Flush())
}

func TestWriteBackupMissingListPart(t *testing.T) {
	db := newStreamTestDB(t)
	intact := x.AttrInRootNamespace("backup.intact")
	missing := x.AttrInRootNamespace("backup.missing")
	writeStreamTestPredicate(t, db, intact, 0)
	writeStreamTestPredicate(t, db, missing, 100)

	// Incremental backups use a separate iterator to read all versions of a list.
	for _, tc := range []struct {
		name    string
		attr    string
		since   uint64
		wantErr error
	}{
		{"full/intact", intact, 0, nil},
		{"full/missing", missing, 0, badger.ErrKeyNotFound},
		{"incremental/intact", intact, 5, nil},
		{"incremental/missing", missing, 5, badger.ErrKeyNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bp := NewBackupProcessor(db, &pb.BackupRequest{
				Destination: t.TempDir(),
				GroupId:     1,
				ReadTs:      10,
				SinceTs:     tc.since,
				UnixTs:      "test",
				Predicates:  []string{tc.attr},
			})
			defer bp.Close()
			_, err := bp.WriteBackup(t.Context())
			require.ErrorIs(t, err, tc.wantErr)
		})
	}
}
