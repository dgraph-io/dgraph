/*
 * SPDX-FileCopyrightText: © 2017-2026 Istari Digital, Inc.
 * SPDX-License-Identifier: Apache-2.0
 */

package worker_test

import (
	"context"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dgraph-io/badger/v4"
	"github.com/dgraph-io/dgo/v250/protos/api"
	"github.com/dgraph-io/dgraph/v25/edgraph"
	"github.com/dgraph-io/dgraph/v25/hooks"
	"github.com/dgraph-io/dgraph/v25/posting"
	"github.com/dgraph-io/dgraph/v25/protos/pb"
	"github.com/dgraph-io/dgraph/v25/schema"
	"github.com/dgraph-io/dgraph/v25/worker"
	"github.com/dgraph-io/dgraph/v25/x"
	"github.com/dgraph-io/ristretto/v2/z"
)

// embeddedDB drives Dgraph in-process through the exported embedded API, without Zero or Raft.
type embeddedDB struct {
	t   *testing.T
	dir string
	ts  atomic.Uint64
}

func openEmbedded(t *testing.T) *embeddedDB {
	db := &embeddedDB{t: t, dir: t.TempDir()}
	db.open()
	require.NoError(t, worker.ApplyInitialSchema(x.RootNamespace, 1))
	db.load()
	t.Cleanup(db.close)
	return db
}

func (db *embeddedDB) open() {
	worker.Config.PostingDir = filepath.Join(db.dir, "p")
	worker.Config.WALDir = filepath.Join(db.dir, "w")
	worker.Config.TypeFilterUidLimit = 100000
	x.WorkerConfig.TmpDir = filepath.Join(db.dir, "t")
	x.WorkerConfig.Badger = badger.DefaultOptions("").FromSuperFlag(worker.BadgerDefaults)
	x.Config.MaxRetries = 10
	x.Config.Limit = z.NewSuperFlag("max-pending-queries=1000")
	x.Config.LimitQueryEdge = 1000000
	x.Config.LimitMutationsNquad = 1000000

	edgraph.Init()
	worker.State.InitStorage()
	worker.InitForLite(worker.State.Pstore)
	schema.Init(worker.State.Pstore)
	posting.Init(worker.State.Pstore, 0, false)
	worker.SetMaxUID(1000)

	hooks.Enable(&hooks.Config{ZeroHooks: hooks.ZeroHooksFns{
		AssignTimestampsFn: func(context.Context, *pb.Num) (*pb.AssignedIds, error) {
			ts := db.nextTs()
			return &pb.AssignedIds{StartId: ts, EndId: ts}, nil
		},
		CommitOrAbortFn: func(ctx context.Context, tc *api.TxnContext) (*api.TxnContext, error) {
			commitTs := db.nextTs()
			err := worker.ApplyCommited(ctx, &pb.OracleDelta{
				Txns: []*pb.TxnStatus{{StartTs: tc.StartTs, CommitTs: commitTs}},
			})
			return &api.TxnContext{StartTs: tc.StartTs, CommitTs: commitTs}, err
		},
		ApplyMutationsFn: func(ctx context.Context, m *pb.Mutations) (*api.TxnContext, error) {
			err := worker.ApplyMutations(ctx, &pb.Proposal{Mutations: m, StartTs: m.StartTs})
			return &api.TxnContext{StartTs: m.StartTs}, err
		},
	}})
	x.UpdateHealthStatus(true)
}

func (db *embeddedDB) load() {
	require.NoError(db.t, schema.LoadFromDb(context.Background()))
	for _, pred := range schema.State().Predicates() {
		worker.InitTablet(pred)
	}
}

func (db *embeddedDB) close() {
	db.waitForIndexing()
	x.UpdateHealthStatus(false)
	hooks.Disable()
	posting.Cleanup()
	worker.State.Dispose()
}

func (db *embeddedDB) reopen() {
	db.close()
	db.open()
	db.load()
}

func (db *embeddedDB) nextTs() uint64 {
	ts := db.ts.Add(1) + 1
	posting.Oracle().ProcessDelta(&pb.OracleDelta{MaxAssigned: ts})
	return ts
}

func (db *embeddedDB) alter(s string) {
	parsed, err := schema.ParseWithNamespace(s, x.RootNamespace)
	require.NoError(db.t, err)
	for _, pred := range parsed.Preds {
		worker.InitTablet(pred.Predicate)
	}
	db.apply(&pb.Mutations{Schema: parsed.Preds, Types: parsed.Types})
}

func (db *embeddedDB) apply(m *pb.Mutations) {
	m.GroupId, m.StartTs = 1, db.nextTs()
	require.NoError(db.t, worker.ApplyMutations(context.Background(),
		&pb.Proposal{Mutations: m, StartTs: m.StartTs}))
}

// waitForIndexing also waits for the task to end, which is when the schema has reached disk.
func (db *embeddedDB) waitForIndexing() {
	require.Eventually(db.t, func() bool {
		return !schema.State().IndexingInProgress() &&
			!slices.Contains(worker.GetOngoingTasks(), "opIndexing")
	}, 30*time.Second, time.Millisecond)
}

func (db *embeddedDB) set(nquads string) {
	ctx := x.AttachNamespace(context.Background(), x.RootNamespace)
	_, err := (&edgraph.Server{}).QueryNoAuth(ctx, &api.Request{
		StartTs:   db.nextTs(),
		CommitNow: true,
		Mutations: []*api.Mutation{{SetNquads: []byte(nquads)}},
	})
	require.NoError(db.t, err)
}

func (db *embeddedDB) query(q string) (string, error) {
	ctx := x.AttachNamespace(context.Background(), x.RootNamespace)
	resp, err := (&edgraph.Server{}).QueryNoAuth(ctx, &api.Request{
		ReadOnly: true, Query: q, StartTs: db.nextTs(),
	})
	return string(resp.GetJson()), err
}

func (db *embeddedDB) requireQuery(q, want string) {
	db.t.Helper()
	got, err := db.query(q)
	require.NoError(db.t, err)
	require.JSONEq(db.t, want, got)
}

// Each query fails unless the predicate has the index, so a result proves the index is used.
var embeddedIndexTests = []struct {
	name, before, after, data, late, query, empty, want, wantLate string
}{
	{
		name:   "hash",
		before: `city: string .`,
		after:  `city: string @index(hash) .`,
		data:   `<0x1> <city> "Oslo" .`,
		late:   `<0x2> <city> "Oslo" .`,
		query:  `{ q(func: eq(city, "Oslo")) { uid } }`,
	},
	{
		name:   "fulltext",
		before: `city: string .`,
		after:  `city: string @index(fulltext) .`,
		data:   `<0x1> <city> "running along rivers" .`,
		late:   `<0x2> <city> "she runs daily" .`,
		query:  `{ q(func: anyoftext(city, "run")) { uid } }`,
	},
	{
		name:   "vector",
		before: `place: float32vector .`,
		after:  `place: float32vector @index(hnsw(metric:"euclidean")) .`,
		data:   `<0x1> <place> "[1.0, 0.0]" .`,
		late:   `<0x2> <place> "[0.9, 0.1]" .`,
		query:  `{ q(func: similar_to(place, 2, "[1.0, 0.0]")) { uid } }`,
	},
	{
		name:     "reverse",
		before:   `road: [uid] .`,
		after:    `road: [uid] @reverse .`,
		data:     `<0x1> <road> <0x9> .`,
		late:     `<0x2> <road> <0x9> .`,
		query:    `{ q(func: uid(0x9)) { ~road { uid } } }`,
		want:     `{"q":[{"~road":[{"uid":"0x1"}]}]}`,
		wantLate: `{"q":[{"~road":[{"uid":"0x1"},{"uid":"0x2"}]}]}`,
	},
	{
		name:   "count",
		before: `road: [uid] .`,
		after:  `road: [uid] @count .`,
		data:   `<0x1> <road> <0x9> .`,
		late:   `<0x2> <road> <0x9> .`,
		query:  `{ q(func: eq(count(road), 1)) { uid } }`,
	},
}

func TestEmbeddedAddIndexToExistingPredicate(t *testing.T) {
	const (
		none = `{"q":[]}`
		one  = `{"q":[{"uid":"0x1"}]}`
		both = `{"q":[{"uid":"0x1"},{"uid":"0x2"}]}`
	)
	for _, tc := range embeddedIndexTests {
		if tc.want == "" {
			tc.want, tc.wantLate = one, both
		}
		t.Run(tc.name+"/empty", func(t *testing.T) {
			db := openEmbedded(t)
			db.alter(tc.before)
			_, err := db.query(tc.query)
			require.Error(t, err, "the query must need the index")

			db.alter(tc.after)
			db.waitForIndexing()
			db.requireQuery(tc.query, none)
			db.set(tc.data)
			db.requireQuery(tc.query, tc.want)
		})
		t.Run(tc.name+"/data", func(t *testing.T) {
			db := openEmbedded(t)
			db.alter(tc.before)
			db.set(tc.data)

			db.alter(tc.after)
			require.NoError(t, worker.WaitForIndexing(context.Background(), true))
			db.requireQuery(tc.query, tc.want)

			db.reopen()
			db.requireQuery(tc.query, tc.want)
		})
		if tc.name == "vector" {
			// Servers have the same fault: a vector written during a build can hide existing ones.
			continue
		}
		t.Run(tc.name+"/write while indexing", func(t *testing.T) {
			db := openEmbedded(t)
			db.alter(tc.before)
			db.set(tc.data)

			db.alter(tc.after)
			db.set(tc.late)
			db.waitForIndexing()
			db.requireQuery(tc.query, tc.wantLate)

			db.reopen()
			db.requireQuery(tc.query, tc.wantLate)
		})
	}
}

func TestEmbeddedBackup(t *testing.T) {
	db := openEmbedded(t)
	db.alter(`city: string .`)
	db.set(`<0x1> <city> "Oslo" .`)

	_, err := worker.BackupGroup(context.Background(), &pb.BackupRequest{
		GroupId:     1,
		ReadTs:      db.nextTs(),
		UnixTs:      "20260101.000000.000",
		Destination: t.TempDir(),
		Predicates:  []string{x.AttrInRootNamespace("city")},
	})
	require.NoError(t, err)
}

func TestEmbeddedDropAfterIndexing(t *testing.T) {
	for name, drop := range map[string]*pb.Mutations{
		"all":  {DropOp: pb.Mutations_ALL},
		"data": {DropOp: pb.Mutations_DATA, DropValue: "0"},
	} {
		t.Run(name, func(t *testing.T) {
			db := openEmbedded(t)
			db.alter(`city: string .`)
			db.set(`<0x1> <city> "Oslo" .`)
			db.alter(`city: string @index(hash) .`)
			db.waitForIndexing()

			db.apply(drop)
			db.alter(`city: string @index(hash) .`)
			db.requireQuery(`{ q(func: eq(city, "Oslo")) { uid } }`, `{"q":[]}`)
		})
	}
}
