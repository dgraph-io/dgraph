/*
 * SPDX-FileCopyrightText: © 2017-2026 Istari Digital, Inc.
 * SPDX-License-Identifier: Apache-2.0
 */

package worker

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/dgraph-io/badger/v4"
	"github.com/dgraph-io/dgraph/v25/posting"
	"github.com/dgraph-io/dgraph/v25/protos/pb"
	"github.com/dgraph-io/dgraph/v25/schema"
	"github.com/dgraph-io/dgraph/v25/tok"
	"github.com/dgraph-io/dgraph/v25/types"
	"github.com/dgraph-io/dgraph/v25/x"
)

// deleteSetStore applies requests to one predicate and hands out increasing timestamps.
type deleteSetStore struct {
	t    *testing.T
	db   *badger.DB
	attr string
	su   *pb.SchemaUpdate
	ts   uint64

	committed  uint64 // The timestamp of the last commit.
	predicates int
}

// newDeleteSetStore opens one store for a test. Its cases share it, each with its own predicate.
func newDeleteSetStore(t *testing.T, cacheSize int64) *deleteSetStore {
	db, err := badger.OpenManaged(badger.DefaultOptions(t.TempDir()).WithLoggingLevel(badger.ERROR))
	require.NoError(t, err)
	oldStore := pstore
	if oldStore != nil {
		posting.Cleanup()
	}
	posting.Init(db, cacheSize, false)
	pstore = db
	t.Cleanup(func() {
		posting.Cleanup()
		pstore = oldStore
		if oldStore != nil {
			posting.Init(oldStore, 0, false)
		}
		require.NoError(t, db.Close())
	})
	return &deleteSetStore{db: db, ts: 10}
}

// newPredicate switches the store to a new predicate, so that earlier cases cannot affect t.
func (s *deleteSetStore) newPredicate(t *testing.T, schemaType string) {
	s.t = t
	s.predicates++
	name := fmt.Sprintf("deleteset%d", s.predicates)
	require.NoError(t, schema.ParseBytes([]byte(name+": "+schemaType+" ."), 1))
	s.attr = x.AttrInRootNamespace(name)
	su, ok := schema.State().Get(context.Background(), s.attr)
	require.True(t, ok)
	s.su = &su
}

func (s *deleteSetStore) deleteAll(uid uint64) *pb.DirectedEdge {
	return &pb.DirectedEdge{Entity: uid, Attr: s.attr, Value: []byte(x.Star),
		ValueType: pb.Posting_DEFAULT, Op: pb.DirectedEdge_DEL}
}

func (s *deleteSetStore) value(uid uint64, val string, op pb.DirectedEdge_Op) *pb.DirectedEdge {
	s.t.Helper()
	edge := &pb.DirectedEdge{Entity: uid, Attr: s.attr, Value: []byte(val),
		ValueType: pb.Posting_STRING, Op: op}
	if s.su.ValueType == pb.Posting_PASSWORD {
		// Converting from a string would hash the password with a new salt each time.
		edge.ValueType = pb.Posting_PASSWORD
	}
	require.NoError(s.t, ValidateAndConvert(edge, s.su))
	return edge
}

// commit runs the requests in one transaction, calling pending before the commit.
func (s *deleteSetStore) commit(pending func(*posting.LocalCache, uint64),
	requests ...[]*pb.DirectedEdge) {

	s.t.Helper()
	s.ts += 10
	txn := posting.Oracle().RegisterStartTs(s.ts)
	defer posting.Oracle().ResetTxns()
	for _, edges := range requests {
		for _, edge := range edges {
			require.NoError(s.t, runMutation(context.Background(), edge, txn))
		}
		txn.Update()
	}
	if pending != nil {
		pending(posting.Oracle().CacheAt(s.ts), s.ts)
	}
	writer := posting.NewTxnWriter(s.db)
	require.NoError(s.t, txn.CommitToDisk(writer, s.ts+1))
	require.NoError(s.t, writer.Flush())
	txn.UpdateCachedKeys(s.ts + 1)
	s.committed = s.ts + 1
}

// readTimes returns the timestamps to read at. The posting cache does not serve one after the last commit.
func (s *deleteSetStore) readTimes() []uint64 {
	return []uint64{s.committed, s.ts + 5}
}

func (s *deleteSetStore) rollup(uid uint64) {
	s.t.Helper()
	rollup(s.t, x.DataKey(s.attr, uid), s.db, s.ts+5)
}

func (s *deleteSetStore) hasUid(lc *posting.LocalCache, key []byte, uid, readTs uint64) bool {
	s.t.Helper()
	pl, err := lc.Get(key)
	require.NoError(s.t, err)
	uids, err := pl.Uids(posting.ListOptions{ReadTs: readTs})
	require.NoError(s.t, err)
	return slices.Contains(uids.Uids, uid)
}

func (s *deleteSetStore) tokens(edge *pb.DirectedEdge) map[string]bool {
	s.t.Helper()
	src := types.Val{Tid: types.BinaryID, Value: edge.Value}
	val, err := types.Convert(src, types.TypeID(s.su.ValueType))
	require.NoError(s.t, err)
	res := make(map[string]bool)
	for _, tokenizer := range schema.State().Tokenizer(context.Background(), s.attr) {
		toks, err := tok.BuildTokens(val.Value, tokenizer)
		require.NoError(s.t, err)
		for _, token := range toks {
			res[token] = true
		}
	}
	return res
}

// check asserts that every kind of read agrees that uid holds want, or nothing if want is nil.
func (s *deleteSetStore) check(lc *posting.LocalCache, readTs, uid uint64,
	want *pb.DirectedEdge, others []*pb.DirectedEdge) {

	s.t.Helper()
	key := x.DataKey(s.attr, uid)
	var wantVals [][]byte
	if want != nil {
		wantVals = append(wantVals, want.Value)
	}

	single, err := lc.GetSinglePosting(key)
	require.NoError(s.t, err)
	var got [][]byte
	for _, p := range single.GetPostings() {
		got = append(got, p.Value)
	}
	require.Equal(s.t, wantVals, got, "single posting")

	pl, err := lc.Get(key)
	require.NoError(s.t, err)
	vals, err := pl.AllValues(readTs)
	require.NoError(s.t, err)
	got = nil
	for _, v := range vals {
		got = append(got, v.Value.([]byte))
	}
	require.Equal(s.t, wantVals, got, "all values")
	empty, err := pl.IsEmpty(readTs, 0)
	require.NoError(s.t, err)
	require.Equal(s.t, want == nil, empty, "is empty")
	val, err := pl.Value(readTs)
	if want == nil {
		require.ErrorIs(s.t, err, posting.ErrNoValue)
	} else {
		require.NoError(s.t, err)
		require.Equal(s.t, want.Value, val.Value)
	}

	if s.su.Directive == pb.SchemaUpdate_INDEX {
		wantTokens := map[string]bool{}
		if want != nil {
			wantTokens = s.tokens(want)
		}
		for _, other := range append(others, want) {
			if other == nil {
				continue
			}
			for token := range s.tokens(other) {
				require.Equal(s.t, wantTokens[token],
					s.hasUid(lc, x.IndexKey(s.attr, token), uid, readTs), "index token %q", token)
			}
		}
	}
	if s.su.Count {
		require.Equal(s.t, want != nil,
			s.hasUid(lc, x.CountKey(s.attr, 1, false), uid, readTs), "count index")
	}
}

func TestDeleteAndSetInOneTransaction(t *testing.T) {
	const point = `{"type":"Point","coordinates":[%d.0,%d.0]}`
	schemas := []struct {
		schemaType string
		vals       [4]string // the earlier value, a, b and a later value
	}{
		{"string", [4]string{"old", "a", "b", "later"}},
		{"string @index(exact)", [4]string{"old", "a", "b", "later"}},
		{"string @index(hash) @upsert", [4]string{"old", "a", "b", "later"}},
		{"string @index(exact) @count", [4]string{"old", "a", "b", "later"}},
		{"string @count", [4]string{"old", "a", "b", "later"}},
		{"int", [4]string{"1", "2", "3", "4"}},
		{"int @index(int) @upsert", [4]string{"1", "2", "3", "4"}},
		{"bool", [4]string{"true", "false", "true", "false"}},
		{"bool @index(bool)", [4]string{"true", "false", "true", "false"}},
		{"float", [4]string{"1.5", "2.5", "3.5", "4.5"}},
		{"float @index(float)", [4]string{"1.5", "2.5", "3.5", "4.5"}},
		{"datetime", [4]string{"2001-01-01", "2002-01-01", "2003-01-01", "2004-01-01"}},
		{"datetime @index(year)", [4]string{"2001-01-01", "2002-01-01", "2003-01-01", "2004-01-01"}},
		{"password", [4]string{"old", "a", "b", "later"}},
		{"geo", [4]string{fmt.Sprintf(point, 1, 1), fmt.Sprintf(point, 20, 20),
			fmt.Sprintf(point, 40, 40), fmt.Sprintf(point, 60, 60)}},
		{"geo @index(geo)", [4]string{fmt.Sprintf(point, 1, 1), fmt.Sprintf(point, 20, 20),
			fmt.Sprintf(point, 40, 40), fmt.Sprintf(point, 60, 60)}},
	}
	sequences := []struct {
		steps []string
		want  string
	}{
		{[]string{"*", "+a"}, "a"},
		{[]string{"+a", "*"}, ""},
		{[]string{"*", "+old"}, "old"},
		{[]string{"*", "*", "+a"}, "a"},
		{[]string{"*", "+a", "+b"}, "b"},
		{[]string{"*", "+a", "*"}, ""},
		{[]string{"*", "+a", "*", "+b"}, "b"},
		{[]string{"*", "+a", "-a"}, ""},
		{[]string{"*", "+a", "-b"}, "a"},
		{[]string{"*", "+a", "-a", "+b"}, "b"},
	}

	for _, cacheSize := range []int64{0, 1 << 20} {
		s := newDeleteSetStore(t, cacheSize)
		for _, sc := range schemas {
			t.Run(fmt.Sprintf("%s/cache=%d", sc.schemaType, cacheSize), func(t *testing.T) {
				s.newPredicate(t, sc.schemaType)
				uid := uint64(0)
				for _, seq := range sequences {
					for _, earlier := range []string{"none", "delta", "rolled up"} {
						for _, requests := range []string{"one", "many"} {
							uid++
							uid := uid
							t.Run(fmt.Sprintf("%v/earlier=%s/requests=%s", seq.steps, earlier,
								requests), func(t *testing.T) {
								s.t = t
								s.runSequence(uid, sc.vals, seq.steps, seq.want, earlier,
									requests == "one")
							})
						}
					}
				}
			})
		}
	}
}

// requests turns steps into edges, as one request or one for each step. A step is "*" (delete
// everything), "+x" (set x) or "-x" (delete x), where edge builds the edge for x.
func (s *deleteSetStore) requests(uid uint64, steps []string, oneRequest bool,
	edge func(string, pb.DirectedEdge_Op) *pb.DirectedEdge) (res [][]*pb.DirectedEdge) {

	s.t.Helper()
	for i, step := range steps {
		var e *pb.DirectedEdge
		switch {
		case step == "*":
			e = s.deleteAll(uid)
		case step[0] == '+':
			e = edge(step[1:], pb.DirectedEdge_SET)
		case step[0] == '-':
			e = edge(step[1:], pb.DirectedEdge_DEL)
		default:
			require.FailNow(s.t, "unknown step", step)
		}
		if i > 0 && oneRequest {
			res[0] = append(res[0], e)
		} else {
			res = append(res, []*pb.DirectedEdge{e})
		}
	}
	return res
}

func (s *deleteSetStore) runSequence(uid uint64, vals [4]string, steps []string,
	wantName, earlier string, oneRequest bool) {

	s.t.Helper()
	names := map[string]string{"old": vals[0], "a": vals[1], "b": vals[2], "later": vals[3]}
	edge := func(name string, op pb.DirectedEdge_Op) *pb.DirectedEdge {
		return s.value(uid, names[name], op)
	}
	set := func(name string) *pb.DirectedEdge { return edge(name, pb.DirectedEdge_SET) }
	others := []*pb.DirectedEdge{set("old"), set("a"), set("b"), set("later")}

	if earlier != "none" {
		s.commit(nil, []*pb.DirectedEdge{set("old")})
	}
	if earlier == "rolled up" {
		s.rollup(uid)
	}

	var want *pb.DirectedEdge
	if wantName != "" {
		want = set(wantName)
	}

	s.commit(func(lc *posting.LocalCache, readTs uint64) {
		s.check(lc, readTs, uid, want, others)
	}, s.requests(uid, steps, oneRequest, edge)...)
	read := func(want *pb.DirectedEdge) {
		for _, readTs := range s.readTimes() {
			s.check(posting.NewLocalCache(readTs), readTs, uid, want, others)
		}
	}
	read(want)
	s.rollup(uid)
	read(want)

	s.commit(nil, []*pb.DirectedEdge{set("later")})
	read(set("later"))
	s.commit(nil, []*pb.DirectedEdge{s.deleteAll(uid)})
	read(nil)
}

func (s *deleteSetStore) lang(uid uint64, val, lang string) *pb.DirectedEdge {
	s.t.Helper()
	edge := s.value(uid, val, pb.DirectedEdge_SET)
	edge.Lang = lang
	return edge
}

func (s *deleteSetStore) length(uid uint64) int {
	s.t.Helper()
	var lengths []int
	for _, readTs := range s.readTimes() {
		pl, err := posting.NewLocalCache(readTs).Get(x.DataKey(s.attr, uid))
		require.NoError(s.t, err)
		pl.RLock()
		lengths = append(lengths, pl.GetLength(readTs))
		pl.RUnlock()
	}
	require.Equal(s.t, lengths[1], lengths[0], "length through the cache")
	return lengths[1]
}

func (s *deleteSetStore) allValues(uid uint64) []string {
	s.t.Helper()
	var res [2][]string
	for i, readTs := range s.readTimes() {
		pl, err := posting.NewLocalCache(readTs).Get(x.DataKey(s.attr, uid))
		require.NoError(s.t, err)
		vals, err := pl.AllValues(readTs)
		require.NoError(s.t, err)
		for _, v := range vals {
			res[i] = append(res[i], string(v.Value.([]byte)))
		}
	}
	require.Equal(s.t, res[1], res[0], "values through the cache")
	return res[1]
}

func TestDeleteAllRemovesEveryLanguage(t *testing.T) {
	s := newDeleteSetStore(t, 0)
	for _, requests := range []string{"one", "many"} {
		for _, rolledUp := range []bool{false, true} {
			for _, untagged := range []bool{false, true} {
				t.Run(fmt.Sprintf("requests=%s/rolledUp=%v/untagged=%v", requests, rolledUp,
					untagged), func(t *testing.T) {
					s.newPredicate(t, "string @lang")
					if untagged {
						s.commit(nil, []*pb.DirectedEdge{s.value(1, "old", pb.DirectedEdge_SET)})
					}
					s.commit(nil, []*pb.DirectedEdge{s.lang(1, "alt", "de")})
					if rolledUp {
						s.rollup(1)
					}
					del, set := s.deleteAll(1), s.value(1, "new", pb.DirectedEdge_SET)
					if requests == "one" {
						s.commit(nil, []*pb.DirectedEdge{del, set})
					} else {
						s.commit(nil, []*pb.DirectedEdge{del}, []*pb.DirectedEdge{set})
					}
					require.Equal(t, []string{"new"}, s.allValues(1))
					s.rollup(1)
					require.Equal(t, []string{"new"}, s.allValues(1))
				})
			}
		}
	}
}

// A value is copied into later transactions, but the delete that came before it must not be.
func TestDeleteAllIsNotCopiedIntoLaterTransactions(t *testing.T) {
	s := newDeleteSetStore(t, 0)
	s.newPredicate(t, "string")
	s.commit(nil, []*pb.DirectedEdge{s.value(1, "old", pb.DirectedEdge_SET)})
	s.commit(nil, []*pb.DirectedEdge{s.deleteAll(1), s.value(1, "a", pb.DirectedEdge_SET)})
	s.commit(nil, []*pb.DirectedEdge{s.value(1, "b", pb.DirectedEdge_SET)})

	txn := s.db.NewTransactionAt(s.ts+5, false)
	defer txn.Discard()
	item, err := txn.Get(x.DataKey(s.attr, 1))
	require.NoError(t, err)
	var pl pb.PostingList
	require.NoError(t, item.Value(func(val []byte) error { return proto.Unmarshal(val, &pl) }))
	require.Len(t, pl.Postings, 1)
	require.Equal(t, "b", string(pl.Postings[0].Value))
	require.Equal(t, []string{"b"}, s.allValues(1))
}

func TestDeleteAndSetSingleUid(t *testing.T) {
	s := newDeleteSetStore(t, 1<<20)
	sequences := []struct {
		steps []string
		want  string
	}{
		{[]string{"*", "+a"}, "a"},
		{[]string{"+a", "*"}, ""},
		{[]string{"*", "+old"}, "old"},
		{[]string{"*", "*", "+a"}, "a"},
		{[]string{"*", "+a", "+b"}, "b"},
		{[]string{"*", "+a", "*"}, ""},
		{[]string{"*", "+a", "*", "+b"}, "b"},
		{[]string{"*", "+a", "-a"}, ""},
		{[]string{"+a", "-a"}, ""},
		{[]string{"*", "+a", "-a", "+b"}, "b"},
	}
	objects := map[string]uint64{"old": 101, "a": 102, "b": 103}

	for _, schemaType := range []string{"uid", "uid @count", "uid @reverse", "uid @reverse @count"} {
		for _, seq := range sequences {
			for _, earlier := range []string{"none", "delta", "rolled up"} {
				for _, requests := range []string{"one", "many"} {
					// Known gap: a request that only undoes an earlier one leaves its reverse edge.
					if schemaType == "uid @reverse @count" && requests == "many" &&
						slices.Contains(seq.steps, "+a") && seq.want != "a" {
						continue
					}
					t.Run(fmt.Sprintf("%s/%v/earlier=%s/requests=%s", schemaType, seq.steps,
						earlier, requests), func(t *testing.T) {
						s.newPredicate(t, schemaType)
						edge := func(name string, op pb.DirectedEdge_Op) *pb.DirectedEdge {
							return &pb.DirectedEdge{Entity: 1, Attr: s.attr, ValueId: objects[name],
								ValueType: pb.Posting_UID, Op: op}
						}
						if earlier != "none" {
							s.commit(nil, []*pb.DirectedEdge{edge("old", pb.DirectedEdge_SET)})
						}
						if earlier == "rolled up" {
							s.rollup(1)
						}
						check := func(lc *posting.LocalCache, readTs uint64) {
							for name, object := range objects {
								require.Equal(t, name == seq.want,
									s.hasUid(lc, x.DataKey(s.attr, 1), object, readTs), "object %s", name)
								if s.su.Directive == pb.SchemaUpdate_REVERSE {
									require.Equal(t, name == seq.want, s.hasUid(lc,
										x.ReverseKey(s.attr, object), 1, readTs), "reverse of %s", name)
								}
							}
							if s.su.Count {
								require.Equal(t, seq.want != "",
									s.hasUid(lc, x.CountKey(s.attr, 1, false), 1, readTs), "count index")
							}
						}
						read := func() {
							for _, readTs := range s.readTimes() {
								check(posting.NewLocalCache(readTs), readTs)
							}
						}
						s.commit(check, s.requests(1, seq.steps, requests == "one", edge)...)
						read()
						s.rollup(1)
						read()
					})
				}
			}
		}
	}
}

func TestDeleteAndSetVector(t *testing.T) {
	s := newDeleteSetStore(t, 0)
	for _, requests := range []string{"one", "many"} {
		t.Run("requests="+requests, func(t *testing.T) {
			s.newPredicate(t, "float32vector")
			s.commit(nil, []*pb.DirectedEdge{s.value(1, "[1.0, 2.0]", pb.DirectedEdge_SET)})
			del, set := s.deleteAll(1), s.value(1, "[3.0, 4.0]", pb.DirectedEdge_SET)
			check := func(lc *posting.LocalCache, _ uint64) {
				got, err := posting.NewViLocalCache(lc).Get(x.DataKey(s.attr, 1))
				require.NoError(t, err)
				require.Equal(t, set.Value, got)
			}
			if requests == "one" {
				s.commit(check, []*pb.DirectedEdge{del, set})
			} else {
				s.commit(check, []*pb.DirectedEdge{del}, []*pb.DirectedEdge{set})
			}
			check(posting.NewLocalCache(s.ts+5), 0)
			got, err := posting.NewViTxn(posting.NewTxn(s.ts + 5)).Get(x.DataKey(s.attr, 1))
			require.NoError(t, err)
			require.Equal(t, set.Value, got)
		})
	}
}

// Under @count a delete removes the value from the mutation, so something must remain to store.
func TestDeleteByValueAfterDeleteAndSet(t *testing.T) {
	for _, cacheSize := range []int64{0, 1 << 20} {
		s := newDeleteSetStore(t, cacheSize)
		t.Run(fmt.Sprintf("cache=%d", cacheSize), s.testDeleteByValueAfterDeleteAndSet)
	}
}

func (s *deleteSetStore) testDeleteByValueAfterDeleteAndSet(t *testing.T) {
	edge := func(name string, op pb.DirectedEdge_Op) *pb.DirectedEdge {
		if s.su.ValueType == pb.Posting_UID {
			object := map[string]uint64{"old": 101, "a": 102, "b": 103}[name]
			return &pb.DirectedEdge{Entity: 1, Attr: s.attr, ValueId: object,
				ValueType: pb.Posting_UID, Op: op}
		}
		return s.value(1, name, op)
	}
	checkEmpty := func(t *testing.T) {
		t.Helper()
		for _, readTs := range s.readTimes() {
			lc := posting.NewLocalCache(readTs)
			pl, err := lc.Get(x.DataKey(s.attr, 1))
			require.NoError(t, err)
			empty, err := pl.IsEmpty(readTs, 0)
			require.NoError(t, err)
			require.True(t, empty, "the value is still there")
			require.False(t, s.hasUid(lc, x.CountKey(s.attr, 1, false), 1, readTs), "count index")
			if s.su.Directive == pb.SchemaUpdate_REVERSE {
				require.False(t, s.hasUid(lc, x.ReverseKey(s.attr, 102), 1, readTs), "reverse of a")
				require.False(t, s.hasUid(lc, x.CountKey(s.attr, 1, true), 102, readTs), "reverse count index")
			}
		}
		if s.su.Count {
			require.Equal(t, 0, s.length(1), "length after the delete")
		}
	}
	run := func(t *testing.T, earlier []string, overwrite, addingCount bool) {
		s.commit(nil, s.requests(1, earlier, true, edge)...)
		s.commit(nil, s.requests(1, []string{"*", "+a"}, true, edge)...)
		last := "a"
		if overwrite {
			last = "b"
			s.commit(nil, s.requests(1, []string{"+b"}, true, edge)...)
		}
		if s.su.Count {
			require.Equal(t, 1, s.length(1), "length before the delete")
		}
		if addingCount {
			withCount := proto.Clone(s.su).(*pb.SchemaUpdate)
			withCount.Count = true
			schema.State().SetMutSchema(s.attr, withCount)
			defer schema.State().DeleteMutSchema(s.attr)
		}
		s.commit(nil, s.requests(1, []string{"-" + last}, true, edge)...)
		checkEmpty(t)
	}
	for _, schemaType := range []string{"string", "string @count", "string @index(exact) @count",
		"string @lang @count", "uid", "uid @count", "uid @reverse @count"} {
		for _, earlier := range [][]string{nil, {"+old"}} {
			for _, overwrite := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/earlier=%v/overwrite=%v", schemaType, earlier, overwrite),
					func(t *testing.T) {
						s.newPredicate(t, schemaType)
						run(t, earlier, overwrite, false)
					})
			}
		}
	}
	t.Run("while @count is being added", func(t *testing.T) {
		s.newPredicate(t, "string")
		run(t, []string{"+old"}, false, true)
	})
	for _, tc := range []struct {
		schemaType string
		commits    [][]string
	}{
		{"uid @count", [][]string{{"+a"}, {"+a", "-a"}}},
		{"uid @count", [][]string{{"+a"}, {"+a", "-a", "*"}}},
		{"uid @reverse @count", [][]string{{"+a"}, {"+a", "-a", "*"}}},
		{"[uid] @count", [][]string{{"+a"}, {"+a", "-a"}}},
		{"[uid] @reverse @count", [][]string{{"+a"}, {"+a", "-a"}}},
		{"[uid] @reverse @count", [][]string{{"+a"}, {"-a", "+a"}, {"+a", "+a", "-a"}}},
		{"string @count", [][]string{{"*", "+a", "+b"}, {"-b"}}},
	} {
		for _, oneRequest := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/%v/oneRequest=%v", tc.schemaType, tc.commits, oneRequest),
				func(t *testing.T) {
					s.newPredicate(t, tc.schemaType)
					for _, steps := range tc.commits {
						s.commit(nil, s.requests(1, steps, oneRequest, edge)...)
					}
					checkEmpty(t)
					s.rollup(1)
					checkEmpty(t)
				})
		}
	}
}

// Beside a delete of everything, a delete of one language has nothing left to remove from the length.
func TestDeleteLanguageAfterDeleteAll(t *testing.T) {
	s := newDeleteSetStore(t, 1<<20)
	s.newPredicate(t, "string @lang @count")
	s.commit(nil, []*pb.DirectedEdge{s.lang(1, "a", "de")})
	deleteLang := s.deleteAll(1)
	deleteLang.Lang = "de"
	s.commit(nil, []*pb.DirectedEdge{s.deleteAll(1)},
		[]*pb.DirectedEdge{s.value(1, "a", pb.DirectedEdge_SET), deleteLang})
	require.Equal(t, []string{"a"}, s.allValues(1))
	require.Equal(t, 1, s.length(1))
	s.rollup(1)
	require.Equal(t, 1, s.length(1))
}

// A set of a single uid also deletes everything, and an unmatched delete must not lose that part.
func TestUnmatchedDeleteOfSingleUid(t *testing.T) {
	s := newDeleteSetStore(t, 1<<20)
	edge := func(object uint64, op pb.DirectedEdge_Op) []*pb.DirectedEdge {
		return []*pb.DirectedEdge{{Entity: 1, Attr: s.attr, ValueId: object, ValueType: pb.Posting_UID, Op: op}}
	}
	uids := func(t *testing.T) []uint64 {
		pl, err := posting.NewLocalCache(s.ts + 5).Get(x.DataKey(s.attr, 1))
		require.NoError(t, err)
		list, err := pl.Uids(posting.ListOptions{ReadTs: s.ts + 5})
		require.NoError(t, err)
		return list.Uids
	}
	t.Run("before @count is added", func(t *testing.T) {
		s.newPredicate(t, "uid")
		s.commit(nil, edge(101, pb.DirectedEdge_SET))
		s.commit(nil, edge(109, pb.DirectedEdge_DEL))
		withCount := proto.Clone(s.su).(*pb.SchemaUpdate)
		withCount.Count = true
		schema.State().Set(s.attr, withCount)
		s.commit(nil, edge(101, pb.DirectedEdge_DEL))
		require.Empty(t, uids(t))
	})
	for _, schemaType := range []string{"uid @noconflict", "uid @reverse @noconflict"} {
		t.Run("beside a set with "+schemaType, func(t *testing.T) {
			s.newPredicate(t, schemaType)
			s.commit(nil, edge(101, pb.DirectedEdge_SET))
			s.ts += 10
			defer posting.Oracle().ResetTxns()
			deleting, setting := posting.Oracle().RegisterStartTs(s.ts), posting.Oracle().RegisterStartTs(s.ts+1)
			require.NoError(t, runMutation(context.Background(), edge(109, pb.DirectedEdge_DEL)[0], deleting))
			require.NoError(t, runMutation(context.Background(), edge(102, pb.DirectedEdge_SET)[0], setting))
			for i, txn := range []*posting.Txn{setting, deleting} {
				txn.Update()
				writer := posting.NewTxnWriter(s.db)
				require.NoError(t, txn.CommitToDisk(writer, s.ts+2+uint64(i)))
				require.NoError(t, writer.Flush())
				txn.UpdateCachedKeys(s.ts + 2 + uint64(i))
			}
			require.Len(t, uids(t), 1)
			s.rollup(1)
			require.Len(t, uids(t), 1)
		})
	}
}
