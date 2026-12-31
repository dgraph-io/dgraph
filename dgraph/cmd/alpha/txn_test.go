//go:build integration

/*
 * SPDX-FileCopyrightText: © 2017-2026 Istari Digital, Inc.
 * SPDX-License-Identifier: Apache-2.0
 */

package alpha

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/dgraph-io/dgo/v250"
	"github.com/dgraph-io/dgo/v250/protos/api"
)

func TestTxnRead1(t *testing.T) {
	op := &api.Operation{}
	op.DropAll = true
	require.NoError(t, dg.Alter(context.Background(), op))

	txn := dg.NewTxn()
	mu := &api.Mutation{}
	mu.SetJson = []byte(`{"name": "Manish"}`)
	assigned, err := txn.Mutate(context.Background(), mu)
	if err != nil {
		log.Fatalf("Error while running mutation: %v\n", err)
	}
	if len(assigned.Uids) != 1 {
		log.Fatalf("Error. Nothing assigned. %+v\n", assigned)
	}
	uid := retrieveUids(t, assigned.Uids)[0]
	q := fmt.Sprintf(`{ me(func: uid(%s)) { name }}`, uid)
	resp, err := txn.Query(context.Background(), q)
	if err != nil {
		log.Fatalf("Error while running query: %v\n", err)
	}
	require.True(t, bytes.Equal(resp.Json, []byte("{\"me\":[{\"name\":\"Manish\"}]}")))
	require.NoError(t, txn.Commit(context.Background()))
}

// readTs < commitTs
func TestTxnRead2(t *testing.T) {
	txn := dg.NewTxn()

	mu := &api.Mutation{}
	mu.SetJson = []byte(`{"name": "Manish"}`)
	assigned, err := txn.Mutate(context.Background(), mu)
	if err != nil {
		log.Fatalf("Error while running mutation: %v\n", err)
	}
	if len(assigned.Uids) != 1 {
		log.Fatalf("Error. Nothing assigned. %+v\n", assigned)
	}
	var uid string
	for _, u := range assigned.Uids {
		uid = u
	}

	txn2 := dg.NewTxn()

	q := fmt.Sprintf(`{ me(func: uid(%s)) { name }}`, uid)
	resp, err := txn2.Query(context.Background(), q)
	if err != nil {
		log.Fatalf("Error while running query: %v\n", err)
	}
	require.Truef(t, bytes.Equal(resp.Json, []byte("{\"me\":[]}")), "%s", resp.Json)
	require.NoError(t, txn.Commit(context.Background()))
}

// readTs > commitTs
func TestTxnRead3(t *testing.T) {
	op := &api.Operation{}
	op.DropAttr = "name"
	attempts := 0
	for attempts < 10 {
		if err := dg.Alter(context.Background(), op); err == nil {
			break
		}
		attempts++
	}

	txn := dg.NewTxn()

	mu := &api.Mutation{}
	mu.SetJson = []byte(`{"name": "Manish"}`)
	assigned, err := txn.Mutate(context.Background(), mu)
	if err != nil {
		log.Fatalf("Error while running mutation: %v\n", err)
	}
	if len(assigned.Uids) != 1 {
		log.Fatalf("Error. Nothing assigned. %+v\n", assigned)
	}
	var uid string
	for _, u := range assigned.Uids {
		uid = u
	}

	require.NoError(t, txn.Commit(context.Background()))
	txn = dg.NewTxn()
	q := fmt.Sprintf(`{ me(func: uid(%s)) { name }}`, uid)
	resp, err := txn.Query(context.Background(), q)
	if err != nil {
		log.Fatalf("Error while running query: %v\n", err)
	}
	require.True(t, bytes.Equal(resp.Json, []byte("{\"me\":[{\"name\":\"Manish\"}]}")))
}

// readTs > commitTs
func TestTxnRead4(t *testing.T) {
	txn := dg.NewTxn()

	mu := &api.Mutation{}
	mu.SetJson = []byte(`{"name": "Manish"}`)
	assigned, err := txn.Mutate(context.Background(), mu)
	if err != nil {
		log.Fatalf("Error while running mutation: %v\n", err)
	}
	if len(assigned.Uids) != 1 {
		log.Fatalf("Error. Nothing assigned. %+v\n", assigned)
	}
	var uid string
	for _, u := range assigned.Uids {
		uid = u
	}

	require.NoError(t, txn.Commit(context.Background()))
	txn2 := dg.NewTxn()

	txn3 := dg.NewTxn()
	mu = &api.Mutation{}
	mu.SetJson = []byte(fmt.Sprintf(`{"uid": "%s", "name": "Manish2"}`, uid))
	_, err = txn3.Mutate(context.Background(), mu)
	if err != nil {
		log.Fatalf("Error while running mutation: %v\n", err)
	}
	q := fmt.Sprintf(`{ me(func: uid(%s)) { name }}`, uid)
	resp, err := txn2.Query(context.Background(), q)
	if err != nil {
		log.Fatalf("Error while running query: %v\n", err)
	}
	require.True(t, bytes.Equal(resp.Json, []byte("{\"me\":[{\"name\":\"Manish\"}]}")))

	require.NoError(t, txn3.Commit(context.Background()))

	txn4 := dg.NewTxn()
	q = fmt.Sprintf(`{ me(func: uid(%s)) { name }}`, uid)
	resp, err = txn4.Query(context.Background(), q)
	if err != nil {
		log.Fatalf("Error while running query: %v\n", err)
	}
	require.True(t, bytes.Equal(resp.Json, []byte("{\"me\":[{\"name\":\"Manish2\"}]}")))
}

func TestTxnRead5(t *testing.T) {
	txn := dg.NewTxn()

	mu := &api.Mutation{}
	mu.SetJson = []byte(`{"name": "Manish"}`)
	assigned, err := txn.Mutate(context.Background(), mu)
	if err != nil {
		log.Fatalf("Error while running mutation: %v\n", err)
	}
	if len(assigned.Uids) != 1 {
		log.Fatalf("Error. Nothing assigned. %+v\n", assigned)
	}
	var uid string
	for _, u := range assigned.Uids {
		uid = u
	}

	require.NoError(t, txn.Commit(context.Background()))
	q := fmt.Sprintf(`{ me(func: uid(%s)) { name }}`, uid)

	txn = dg.NewReadOnlyTxn()
	resp, err := txn.Query(context.Background(), q)
	if err != nil {
		log.Fatalf("Error while running query: %v\n", err)
	}
	require.True(t, bytes.Equal(resp.Json, []byte("{\"me\":[{\"name\":\"Manish\"}]}")))
	require.True(t, resp.Txn.StartTs > 0)

	mu = &api.Mutation{CommitNow: true}
	mu.SetJson = []byte(fmt.Sprintf("{\"uid\": \"%s\", \"name\": \"Manish2\"}", uid))

	txn = dg.NewTxn()
	res, err := txn.Mutate(context.Background(), mu)
	if err != nil {
		log.Fatalf("Error while running mutation: %v\n", err)
	}
	require.True(t, res.Txn.StartTs > 0)
	txn = dg.NewReadOnlyTxn()
	resp, err = txn.Query(context.Background(), q)
	if err != nil {
		log.Fatalf("Error while running query: %v\n", err)
	}
	require.True(t, bytes.Equal(resp.Json, []byte(`{"me":[{"name":"Manish2"}]}`)))
}

func TestConflict(t *testing.T) {
	op := &api.Operation{}
	op.DropAll = true
	require.NoError(t, dg.Alter(context.Background(), op))

	txn := dg.NewTxn()

	mu := &api.Mutation{}
	mu.SetJson = []byte(`{"name": "Manish"}`)
	assigned, err := txn.Mutate(context.Background(), mu)
	if err != nil {
		log.Fatalf("Error while running mutation: %v\n", err)
	}
	if len(assigned.Uids) != 1 {
		log.Fatalf("Error. Nothing assigned. %+v\n", assigned)
	}
	var uid string
	for _, u := range assigned.Uids {
		uid = u
	}

	txn2 := dg.NewTxn()
	mu = &api.Mutation{}
	mu.SetJson = []byte(fmt.Sprintf(`{"uid": "%s", "name": "Manish"}`, uid))
	_, err = txn2.Mutate(context.Background(), mu)
	require.NoError(t, err)

	require.NoError(t, txn.Commit(context.Background()))
	require.Error(t, txn2.Commit(context.Background()))

	txn = dg.NewTxn()
	q := fmt.Sprintf(`{ me(func: uid(%s)) { name }}`, uid)
	resp, err := txn.Query(context.Background(), q)
	if err != nil {
		log.Fatalf("Error while running query: %v\n", err)
	}
	require.True(t, bytes.Equal(resp.Json, []byte("{\"me\":[{\"name\":\"Manish\"}]}")))
}

// TestConflictAbortReason proves the server emits the categorized abort reason on the
// gRPC status of a write-write conflict: the code stays codes.Aborted (so existing
// clients keep retrying) and the message is prefixed with "conflict: ". This is exactly
// the unflattened status a gRPC client such as dgraph4j receives and parses into
// TxnConflictException.AbortReason.
//
// It must inspect the raw CommitOrAbort response rather than dgo's high-level
// Txn.Commit, because the dgo version this repo builds against replaces any
// codes.Aborted error with the static dgo.ErrAborted, discarding the reason
// (dgraph-io/dgo#288 keeps it).
func TestConflictAbortReason(t *testing.T) {
	op := &api.Operation{}
	op.DropAll = true
	require.NoError(t, dg.Alter(context.Background(), op))

	// First transaction creates a node with a name.
	txn := dg.NewTxn()
	mu := &api.Mutation{}
	mu.SetJson = []byte(`{"name": "Manish"}`)
	assigned, err := txn.Mutate(context.Background(), mu)
	require.NoError(t, err)
	require.Len(t, assigned.Uids, 1)
	var uid string
	for _, u := range assigned.Uids {
		uid = u
	}

	// Second transaction writes the same predicate on the same uid -> conflicts.
	txn2 := dg.NewTxn()
	mu = &api.Mutation{}
	mu.SetJson = []byte(fmt.Sprintf(`{"uid": %q, "name": "Manish"}`, uid))
	resp2, err := txn2.Mutate(context.Background(), mu)
	require.NoError(t, err)
	require.NotEmpty(t, resp2.GetTxn().GetKeys(), "mutation response must carry conflict keys")

	// First commit wins; its commitTs is now greater than txn2's startTs.
	require.NoError(t, txn.Commit(context.Background()))

	// Commit the loser via the raw gRPC stub so we observe the unflattened status the
	// server sends (this repo's dgo replaces it with the reasonless ErrAborted).
	conn, err := grpc.NewClient(alphaSockAdd, grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()
	raw := api.NewDgraphClient(conn)

	// TestMain enables ACL, so the raw stub (unlike the logged-in dg client) must
	// carry the access JWT; CommitOrAbort goes through the same auth interceptor.
	ctx := metadata.NewOutgoingContext(context.Background(),
		metadata.Pairs("accessJwt", hc.AccessJwt))
	_, err = raw.CommitOrAbort(ctx, resp2.GetTxn())
	require.Error(t, err)

	st := status.Convert(err)
	require.Equal(t, codes.Aborted, st.Code(),
		"abort must keep codes.Aborted so existing clients still retry")
	require.True(t, strings.HasPrefix(st.Message(), "conflict: "),
		"abort reason should be categorized as conflict; got %q", st.Message())
	// The category also arrives as an error detail, where a client reads it without parsing.
	require.Equal(t, "conflict", abortCategoryDetail(t, err))
}

// TestPredicateMoveAbortReason proves the "predicate-move" category is surfaced on the
// gRPC status. Zero's checkPreds aborts a commit whose predicate keys don't match the
// tablet's serving group (the same code path that rejects commits during a predicate
// move). We reach it deterministically by committing a real transaction context whose Preds have
// been rewritten to claim a group that doesn't serve the predicate, with conflict Keys
// cleared so hasConflict passes and checkPreds runs.
//
// As with TestConflictAbortReason, it uses the raw CommitOrAbort stub to observe the
// unflattened status the server sends.
func TestPredicateMoveAbortReason(t *testing.T) {
	op := &api.Operation{}
	op.DropAll = true
	require.NoError(t, dg.Alter(context.Background(), op))

	// A normal mutation gives us a valid, fresh TxnContext (real StartTs and Preds).
	txn := dg.NewTxn()
	mu := &api.Mutation{SetJson: []byte(`{"name": "Alice"}`)}
	resp, err := txn.Mutate(context.Background(), mu)
	require.NoError(t, err)

	tc := resp.GetTxn()
	require.NotEmpty(t, tc.GetPreds(), "mutation response must carry predicate keys")

	// Rewrite each predicate key's group id to a group that does not serve it, and drop
	// the conflict keys so hasConflict is false and the commit reaches checkPreds.
	doctored := make([]string, 0, len(tc.GetPreds()))
	for _, p := range tc.GetPreds() {
		// Preds look like "<gid>-<predicate>"; claim a nonexistent group 100.
		if idx := strings.IndexByte(p, '-'); idx >= 0 {
			doctored = append(doctored, "100"+p[idx:])
		}
	}
	require.NotEmpty(t, doctored, "expected parseable predicate keys")
	tc.Preds = doctored
	tc.Keys = nil

	conn, err := grpc.NewClient(alphaSockAdd, grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()
	raw := api.NewDgraphClient(conn)

	ctx := metadata.NewOutgoingContext(context.Background(),
		metadata.Pairs("accessJwt", hc.AccessJwt))
	_, err = raw.CommitOrAbort(ctx, tc)
	require.Error(t, err)

	st := status.Convert(err)
	require.Equal(t, codes.Aborted, st.Code(),
		"abort must keep codes.Aborted so existing clients still retry")
	require.True(t, strings.HasPrefix(st.Message(), "predicate-move: "),
		"abort reason should be categorized as predicate-move; got %q", st.Message())
	require.Equal(t, "predicate-move", abortCategoryDetail(t, err))
}

// abortCategoryDetail returns the category a gRPC client reads from an abort without parsing its
// message: the reason of the ErrorInfo detail in the "dgraph.io" domain, or "" when the status
// carries no such detail. The domain is spelled out here, not taken from the server's constant,
// because this is the name a client has to know.
func abortCategoryDetail(t *testing.T, err error) string {
	t.Helper()
	for _, detail := range status.Convert(err).Details() {
		if info, ok := detail.(*errdetails.ErrorInfo); ok && info.GetDomain() == "dgraph.io" {
			require.Empty(t, info.GetMetadata(), "the detail carries only the category for now")
			return info.GetReason()
		}
	}
	return ""
}

// httpError is the error object the HTTP API returns in its "errors" array.
type httpError struct {
	Message    string                 `json:"message"`
	Extensions map[string]interface{} `json:"extensions"`
}

// postForError sends a request that is expected to fail and returns the error the HTTP API reports.
func postForError(t *testing.T, url, contentType, body string) httpError {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, url, strings.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("X-Dgraph-AccessToken", token.getAccessJWTToken())
	resp, err := (&http.Client{}).Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()

	var out struct {
		Errors []httpError `json:"errors"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&out))
	require.Len(t, out.Errors, 1, "the request was expected to fail")
	return out.Errors[0]
}

// TestAbortErrorInfo covers the cases the tests above do not: an abort on the commit-now path,
// which a different handler returns, an abort the server does not categorize, and both commit paths
// over HTTP.
func TestAbortErrorInfo(t *testing.T) {
	require.NoError(t, dg.Alter(context.Background(), &api.Operation{DropAll: true}))

	conn, err := grpc.NewClient(alphaSockAdd, grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()
	raw := api.NewDgraphClient(conn)
	ctx := metadata.NewOutgoingContext(context.Background(),
		metadata.Pairs("accessJwt", hc.AccessJwt))

	t.Run("commit now", func(t *testing.T) {
		// The winner writes a name and stays open.
		winner := dg.NewTxn()
		assigned, err := winner.Mutate(context.Background(),
			&api.Mutation{SetJson: []byte(`{"name": "Manish"}`)})
		require.NoError(t, err)
		require.Len(t, assigned.Uids, 1)
		var uid string
		for _, u := range assigned.Uids {
			uid = u
		}
		write := &api.Mutation{SetJson: []byte(fmt.Sprintf(`{"uid": %q, "name": "Manish"}`, uid))}

		// The loser opens a transaction with the same write, then the winner commits.
		opened, err := raw.Query(ctx, &api.Request{Mutations: []*api.Mutation{write}})
		require.NoError(t, err)
		require.NoError(t, winner.Commit(context.Background()))

		// The loser's next request asks to commit immediately, so the mutation and the commit are
		// one call and the abort comes back from the query handler.
		_, err = raw.Query(ctx, &api.Request{
			StartTs:   opened.GetTxn().GetStartTs(),
			Hash:      opened.GetTxn().GetHash(),
			Mutations: []*api.Mutation{write},
			CommitNow: true,
		})
		require.Error(t, err)

		st := status.Convert(err)
		require.Equal(t, codes.Aborted, st.Code())
		require.True(t, strings.HasPrefix(st.Message(), "conflict: "), "got %q", st.Message())
		require.Equal(t, "conflict", abortCategoryDetail(t, err))

		// The same request in a new transaction commits.
		_, err = raw.Query(ctx, &api.Request{Mutations: []*api.Mutation{write}, CommitNow: true})
		require.NoError(t, err)
	})

	t.Run("no category", func(t *testing.T) {
		txn := dg.NewTxn()
		resp, err := txn.Mutate(context.Background(),
			&api.Mutation{SetJson: []byte(`{"name": "Alice"}`)})
		require.NoError(t, err)

		// Claim a predicate that no group serves. Zero aborts the commit, and no published
		// category describes that cause, so the message has no prefix.
		tc := resp.GetTxn()
		require.NotEmpty(t, tc.GetPreds(), "mutation response must carry predicate keys")
		for i, p := range tc.Preds {
			tc.Preds[i] = p + "_served_by_no_group"
		}
		tc.Keys = nil

		_, err = raw.CommitOrAbort(ctx, tc)
		require.Error(t, err)

		st := status.Convert(err)
		require.Equal(t, codes.Aborted, st.Code())
		require.True(t, strings.HasPrefix(st.Message(), "Transaction has been aborted. Please retry"),
			"an uncategorized abort must carry no prefix; got %q", st.Message())
		require.Empty(t, abortCategoryDetail(t, err),
			"with no category there is no detail, and the client falls back to the message")
	})

	// Over HTTP the error is a JSON object. Its message is the gRPC error text, so the category is
	// not at the start of it; the extensions name it directly.
	const rdf = `{ set { <0x71> <name> "Bob" . } }`
	wantExtensions := map[string]interface{}{
		"code":   "ErrorInvalidRequest",
		"reason": "conflict",
		"domain": "dgraph.io",
	}
	// openLoser returns a transaction that has written the value and will lose: another
	// transaction writes the same value after it started and commits first.
	openLoser := func(t *testing.T) mutationResponse {
		loser, err := mutationWithTs(mutationInp{body: rdf, typ: "application/rdf"})
		require.NoError(t, err)
		winner, err := mutationWithTs(mutationInp{body: rdf, typ: "application/rdf"})
		require.NoError(t, err)
		require.NoError(t, commitWithTs(winner, false))
		return loser
	}
	txnURL := func(path string, mr mutationResponse) string {
		return fmt.Sprintf("%s%s?startTs=%d&hash=%s", addr, path, mr.startTs, mr.hash)
	}

	t.Run("http commit", func(t *testing.T) {
		loser := openLoser(t)
		body, err := json.Marshal(map[string]interface{}{"keys": loser.keys, "preds": loser.preds})
		require.NoError(t, err)

		got := postForError(t, txnURL("/commit", loser), "application/json", string(body))
		require.Contains(t, got.Message, "conflict: Transaction has been aborted. Please retry")
		require.Equal(t, wantExtensions, got.Extensions)
	})

	t.Run("http commit now", func(t *testing.T) {
		loser := openLoser(t)

		got := postForError(t, txnURL("/mutate", loser)+"&commitNow=true", "application/rdf", rdf)
		require.Contains(t, got.Message, "conflict: Transaction has been aborted. Please retry")
		require.Equal(t, wantExtensions, got.Extensions)
	})

	t.Run("http error that is not an abort", func(t *testing.T) {
		got := postForError(t, addr+"/commit", "application/json", `{}`)
		require.Equal(t, map[string]interface{}{"code": "ErrorInvalidRequest"}, got.Extensions,
			"only an abort with a category adds to extensions")
	})
}

// TestEveryAbortCauseIsReportedAndCounted drives each cause of a server-decided abort that can be
// produced on demand against the live cluster. For each one it checks what the client receives (the
// status, the message and the error detail) and that txn_aborts_total counts exactly one more abort
// under the reason for that cause, so an abort that fires is also recorded.
//
// The causes that depend on timing are not here: a predicate move in flight, a conflict or a stale
// start timestamp found only after the commit timestamp was leased, and a request whose context
// ended. Their category selection is covered by the unit tests in dgraph/cmd/zero.
func TestEveryAbortCauseIsReportedAndCounted(t *testing.T) {
	const legacy = "Transaction has been aborted. Please retry"
	require.NoError(t, dg.Alter(context.Background(), &api.Operation{DropAll: true}))

	conn, err := grpc.NewClient(alphaSockAdd, grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()
	raw := api.NewDgraphClient(conn)
	ctx := metadata.NewOutgoingContext(context.Background(),
		metadata.Pairs("accessJwt", hc.AccessJwt))

	// open returns the context of a transaction that has written one name and is still open.
	open := func(t *testing.T) *api.TxnContext {
		resp, err := dg.NewTxn().Mutate(context.Background(),
			&api.Mutation{SetJson: []byte(`{"name": "Alice"}`)})
		require.NoError(t, err)
		require.NotEmpty(t, resp.GetTxn().GetPreds(), "mutation response must carry predicate keys")
		return resp.GetTxn()
	}
	// withPreds returns an open transaction whose predicate keys were rewritten, with its conflict
	// keys dropped so that the commit reaches the predicate check in Zero.
	withPreds := func(rewrite func(pred string) string) func(*testing.T) *api.TxnContext {
		return func(t *testing.T) *api.TxnContext {
			tc := open(t)
			for i, p := range tc.Preds {
				tc.Preds[i] = rewrite(p)
			}
			tc.Keys = nil
			return tc
		}
	}

	for _, tc := range []struct {
		name string
		// prepare returns the context of a transaction whose commit the server must abort.
		prepare func(t *testing.T) *api.TxnContext
		// wantCategory is the published category; empty means the server reports none, the client
		// falls back to "unknown", and the abort is counted under that.
		wantCategory string
		// wantDetail is a part of the message that names this cause and no other.
		wantDetail string
	}{
		{
			name: "write-write conflict",
			prepare: func(t *testing.T) *api.TxnContext {
				winner := dg.NewTxn()
				assigned, err := winner.Mutate(context.Background(),
					&api.Mutation{SetJson: []byte(`{"name": "Manish"}`)})
				require.NoError(t, err)
				require.Len(t, assigned.Uids, 1)
				var uid string
				for _, u := range assigned.Uids {
					uid = u
				}
				loser, err := dg.NewTxn().Mutate(context.Background(), &api.Mutation{
					SetJson: []byte(fmt.Sprintf(`{"uid": %q, "name": "Manish"}`, uid))})
				require.NoError(t, err)
				require.NoError(t, winner.Commit(context.Background()))
				return loser.GetTxn()
			},
			wantCategory: "conflict",
			wantDetail:   "Another transaction committed to one of the same keys",
		},
		{
			// The key claims a group that does not serve the predicate, which is what a commit sees
			// when the predicate finished moving while the transaction was open.
			name: "predicate moved to another group",
			prepare: withPreds(func(p string) string {
				return "100" + p[strings.IndexByte(p, '-'):]
			}),
			wantCategory: "predicate-move",
			wantDetail:   "Mutation done in group: 100.",
		},
		{
			name:       "predicate served by no group",
			prepare:    withPreds(func(p string) string { return p + "_served_by_no_group" }),
			wantDetail: "_served_by_no_group is nil",
		},
		{
			name:       "malformed predicate key, no group separator",
			prepare:    withPreds(func(string) string { return "nogroupseparator" }),
			wantDetail: "Unable to find group id in nogroupseparator",
		},
		{
			name: "malformed predicate key, group id is not a number",
			prepare: withPreds(func(p string) string {
				return "notanumber" + p[strings.IndexByte(p, '-'):]
			}),
			wantDetail: "unable to parse group id from notanumber-",
		},
		{
			// A schema change on a predicate cancels the transactions that have written to it, and
			// fails with a request to retry until they are gone. The commit that follows finds the
			// transaction already aborted.
			name: "aborted out of band by a schema change",
			prepare: func(t *testing.T) *api.TxnContext {
				pending := open(t)
				require.Eventually(t, func() bool {
					return dg.Alter(context.Background(),
						&api.Operation{Schema: `name: string @index(term) .`}) == nil
				}, 30*time.Second, 200*time.Millisecond, "the schema change never went through")
				return pending
			},
			wantDetail: "It was already aborted before this commit was decided",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wantReason := tc.wantCategory
			if wantReason == "" {
				wantReason = "unknown"
			}
			pending := tc.prepare(t)
			before := fetchTxnAbortsByReason(t)

			_, err := raw.CommitOrAbort(ctx, pending)
			require.Error(t, err)
			st := status.Convert(err)
			require.Equal(t, codes.Aborted, st.Code())
			require.Contains(t, st.Message(), legacy)
			require.Contains(t, st.Message(), tc.wantDetail)
			if tc.wantCategory == "" {
				require.True(t, strings.HasPrefix(st.Message(), legacy),
					"an uncategorized abort must carry no prefix; got %q", st.Message())
			} else {
				require.True(t, strings.HasPrefix(st.Message(), tc.wantCategory+": "),
					"got %q", st.Message())
			}
			require.Equal(t, tc.wantCategory, abortCategoryDetail(t, err))

			// The abort is recorded: one more under its reason, and no change anywhere else.
			want := make(map[string]int, len(before)+1)
			for reason, n := range before {
				want[reason] = n
			}
			want[wantReason]++
			var after map[string]int
			for range 10 {
				after = fetchTxnAbortsByReason(t)
				if after[wantReason] == want[wantReason] {
					break
				}
				time.Sleep(time.Second * 2)
			}
			require.Equal(t, want, after)
		})
	}
}

func TestConflictTimeout(t *testing.T) {
	var uid string
	txn := dg.NewTxn()
	{
		mu := &api.Mutation{}
		mu.SetJson = []byte(`{"name": "Manish"}`)
		assigned, err := txn.Mutate(context.Background(), mu)
		if err != nil {
			log.Fatalf("Error while running mutation: %v\n", err)
		}
		if len(assigned.Uids) != 1 {
			log.Fatalf("Error. Nothing assigned. %+v\n", assigned)
		}
		for _, u := range assigned.Uids {
			uid = u
		}
	}

	txn2 := dg.NewTxn()
	q := fmt.Sprintf(`{ me(func: uid(%s)) { name }}`, uid)
	_, err := txn2.Query(context.Background(), q)
	require.NoError(t, err)

	mu := &api.Mutation{}
	mu.SetJson = []byte(fmt.Sprintf(`{"uid": "%s", "name": "Jan the man"}`, uid))
	_, err = txn2.Mutate(context.Background(), mu)
	if err == nil {
		require.NoError(t, txn2.Commit(context.Background()))
	}

	require.Error(t, txn.Commit(context.Background()))

	txn3 := dg.NewTxn()
	q = fmt.Sprintf(`{ me(func: uid(%s)) { name }}`, uid)
	_, err = txn3.Query(context.Background(), q)
	require.NoError(t, err)
}

func TestConflictTimeout2(t *testing.T) {
	var uid string
	txn := dg.NewTxn()
	{

		mu := &api.Mutation{}
		mu.SetJson = []byte(`{"name": "Manish"}`)
		assigned, err := txn.Mutate(context.Background(), mu)
		if err != nil {
			log.Fatalf("Error while running mutation: %v\n", err)
		}
		if len(assigned.Uids) != 1 {
			log.Fatalf("Error. Nothing assigned. %+v\n", assigned)
		}
		for _, u := range assigned.Uids {
			uid = u
		}
	}

	txn2 := dg.NewTxn()
	mu := &api.Mutation{}
	mu.SetJson = []byte(fmt.Sprintf(`{"uid": "%s", "name": "Jan the man"}`, uid))
	_, err := txn2.Mutate(context.Background(), mu)
	require.NoError(t, err)

	require.NoError(t, txn.Commit(context.Background()))
	require.Error(t, txn2.Commit(context.Background()))

	txn3 := dg.NewTxn()
	mu = &api.Mutation{}
	mu.SetJson = []byte(fmt.Sprintf(`{"uid": "%s", "name": "Jan the man"}`, uid))
	assigned, err := txn3.Mutate(context.Background(), mu)
	if err == nil {
		require.NoError(t, txn3.Commit(context.Background()))
	}
	for _, u := range assigned.Uids {
		uid = u
	}

	txn4 := dg.NewTxn()
	q := fmt.Sprintf(`{ me(func: uid(%s)) { name }}`, uid)
	_, err = txn4.Query(context.Background(), q)
	require.NoError(t, err)
}

func TestIgnoreIndexConflict(t *testing.T) {
	op := &api.Operation{}
	op.DropAll = true
	require.NoError(t, dg.Alter(context.Background(), op))

	op = &api.Operation{}
	op.Schema = `name: string @index(exact) .`
	if err := dg.Alter(context.Background(), op); err != nil {
		log.Fatal(err)
	}

	txn := dg.NewTxn()
	mu := &api.Mutation{}
	mu.SetJson = []byte(`{"name": "Manish"}`)
	assigned, err := txn.Mutate(context.Background(), mu)
	if err != nil {
		log.Fatalf("Error while running mutation: %v\n", err)
	}
	if len(assigned.Uids) != 1 {
		log.Fatalf("Error. Nothing assigned. %+v\n", assigned)
	}
	var uid1, uid2 string
	for _, u := range assigned.Uids {
		uid1 = u
	}

	txn2 := dg.NewTxn()
	mu = &api.Mutation{}
	mu.SetJson = []byte(`{"name": "Manish"}`)
	assigned, err = txn2.Mutate(context.Background(), mu)
	if err != nil {
		log.Fatalf("Error while running mutation: %v\n", err)
	}
	if len(assigned.Uids) != 1 {
		log.Fatalf("Error. Nothing assigned. %+v\n", assigned)
	}
	for _, u := range assigned.Uids {
		uid2 = u
	}

	require.NoError(t, txn.Commit(context.Background()))
	require.NoError(t, txn2.Commit(context.Background()))

	txn = dg.NewTxn()
	q := `{ me(func: eq(name, "Manish")) { uid }}`
	resp, err := txn.Query(context.Background(), q)
	require.NoError(t, err)
	expectedResp := []byte(fmt.Sprintf(`{"me":[{"uid":"%s"},{"uid":"%s"}]}`, uid1, uid2))
	require.Equal(t, expectedResp, resp.Json)
}

func TestReadIndexKeySameTxn(t *testing.T) {
	op := &api.Operation{}
	op.DropAll = true
	require.NoError(t, dg.Alter(context.Background(), op))

	op = &api.Operation{}
	op.Schema = `name: string @index(exact) .`
	if err := dg.Alter(context.Background(), op); err != nil {
		log.Fatal(err)
	}

	txn := dg.NewTxn()
	mu := &api.Mutation{
		CommitNow: true,
		SetJson:   []byte(`{"name": "Manish"}`),
	}
	assigned, err := txn.Mutate(context.Background(), mu)
	if err != nil {
		log.Fatalf("Error while running mutation: %v\n", err)
	}
	if len(assigned.Uids) != 1 {
		log.Fatalf("Error. Nothing assigned. %+v\n", assigned)
	}
	var uid string
	for _, u := range assigned.Uids {
		uid = u
	}

	txn = dg.NewTxn()
	defer func() { require.NoError(t, txn.Discard(context.Background())) }()
	q := `{ me(func: le(name, "Manish")) { uid }}`
	resp, err := txn.Query(context.Background(), q)
	if err != nil {
		log.Fatalf("Error while running query: %v\n", err)
	}
	expectedResp := []byte(fmt.Sprintf(`{"me":[{"uid":"%s"}]}`, uid))
	require.True(t, bytes.Equal(resp.Json, expectedResp))
}

func TestEmailUpsert(t *testing.T) {
	op := &api.Operation{}
	op.DropAll = true
	require.NoError(t, dg.Alter(context.Background(), op))

	op = &api.Operation{}
	op.Schema = `email: string @index(exact) @upsert .`
	if err := dg.Alter(context.Background(), op); err != nil {
		log.Fatal(err)
	}

	txn1 := dg.NewTxn()
	mu := &api.Mutation{}
	mu.SetJson = []byte(`{"uid": "_:user1", "email": "email@email.org"}`)
	_, err := txn1.Mutate(context.Background(), mu)
	assert.Nil(t, err)

	txn2 := dg.NewTxn()
	mu = &api.Mutation{}
	mu.SetJson = []byte(`{"uid": "_:user2", "email": "email@email.org"}`)
	_, err = txn2.Mutate(context.Background(), mu)
	assert.Nil(t, err)

	txn3 := dg.NewTxn()
	mu = &api.Mutation{}
	mu.SetJson = []byte(`{"uid": "_:user3", "email": "email3@email.org"}`)
	_, err = txn3.Mutate(context.Background(), mu)
	assert.Nil(t, err)

	require.NoError(t, txn1.Commit(context.Background()))
	require.NotNil(t, txn2.Commit(context.Background()))
	require.NoError(t, txn3.Commit(context.Background()))
}

// TestFriendList tests that we are not able to set a node to node edge between
// the same nodes concurrently.
func TestFriendList(t *testing.T) {
	op := &api.Operation{}
	op.DropAll = true
	require.NoError(t, dg.Alter(context.Background(), op))

	op = &api.Operation{}
	op.Schema = `
	 friend: [uid] @reverse .`
	if err := dg.Alter(context.Background(), op); err != nil {
		log.Fatal(err)
	}

	txn1 := dg.NewTxn()
	mu := &api.Mutation{}
	mu.SetJson = []byte(`{"uid": "0x01", "friend": [{"uid": "0x02"}]}`)
	_, err := txn1.Mutate(context.Background(), mu)
	assert.Nil(t, err)

	txn2 := dg.NewTxn()
	mu = &api.Mutation{}
	mu.SetJson = []byte(`{"uid": "0x01", "friend": [{"uid": "0x02"}]}`)
	_, err = txn2.Mutate(context.Background(), mu)
	assert.Nil(t, err)

	txn3 := dg.NewTxn()
	mu = &api.Mutation{}
	mu.SetJson = []byte(`{"uid": "0x01", "friend": [{"uid": "0x03"}]}`)
	_, err = txn3.Mutate(context.Background(), mu)
	assert.Nil(t, err)

	require.NoError(t, txn1.Commit(context.Background()))
	require.NotNil(t, txn2.Commit(context.Background()))
	require.NoError(t, txn3.Commit(context.Background()))
}

// TestNameSet tests that we are not able to set a property edge for the same
// subject id concurrently.
func TestNameSet(t *testing.T) {
	op := &api.Operation{}
	op.DropAll = true
	require.NoError(t, dg.Alter(context.Background(), op))

	op = &api.Operation{}
	op.Schema = `name: string .`
	if err := dg.Alter(context.Background(), op); err != nil {
		log.Fatal(err)
	}

	txn1 := dg.NewTxn()
	mu := &api.Mutation{}
	mu.SetJson = []byte(`{"uid": "0x01", "name": "manish"}`)
	_, err := txn1.Mutate(context.Background(), mu)
	assert.Nil(t, err)

	txn2 := dg.NewTxn()
	mu = &api.Mutation{}
	mu.SetJson = []byte(`{"uid": "0x01", "name": "contributor"}`)
	_, err = txn2.Mutate(context.Background(), mu)
	assert.Nil(t, err)

	require.NoError(t, txn1.Commit(context.Background()))
	require.NotNil(t, txn2.Commit(context.Background()))
}

// retrieve the uids in the uidMap in the order of ascending keys
func retrieveUids(t *testing.T, uidMap map[string]string) []string {
	keys := make([]string, 0, len(uidMap))
	for key := range uidMap {
		keys = append(keys, key)
	}

	sort.Slice(keys, func(i, j int) bool {
		num1 := strings.Split(keys[i], ".")[2]

		num2 := strings.Split(keys[j], ".")[2]
		n1, err := strconv.Atoi(num1)
		require.NoError(t, err)
		n2, err := strconv.Atoi(num2)
		require.NoError(t, err)
		return n1 < n2
	})

	uids := make([]string, 0, len(uidMap))
	for _, k := range keys {
		uids = append(uids, uidMap[k])
	}
	return uids
}

func TestSPStar(t *testing.T) {
	op := &api.Operation{}
	op.DropAll = true
	require.NoError(t, dg.Alter(context.Background(), op))

	op = &api.Operation{}
	op.Schema = `friend: [uid] .`
	require.NoError(t, dg.Alter(context.Background(), op))

	txn := dg.NewTxn()
	mu := &api.Mutation{}
	mu.SetJson = []byte(`{"name": "Manish", "friend": [{"name": "Jan"}]}`)
	assigned, err := txn.Mutate(context.Background(), mu)
	require.Equal(t, 2, len(assigned.Uids))
	uid1 := retrieveUids(t, assigned.Uids)[0]
	require.NoError(t, err)
	require.Equal(t, 2, len(assigned.Uids))
	require.NoError(t, txn.Commit(context.Background()))

	txn = dg.NewTxn()
	mu = &api.Mutation{}
	dgo.DeleteEdges(mu, uid1, "friend")
	assigned, err = txn.Mutate(context.Background(), mu)
	require.NoError(t, err)
	require.Equal(t, 0, len(assigned.Uids))

	mu = &api.Mutation{}
	mu.SetJson = []byte(fmt.Sprintf(`{"uid": "%s" ,"name": "Manish", "friend": [{"name": "Jan2"}]}`, uid1))
	assigned, err = txn.Mutate(context.Background(), mu)
	require.NoError(t, err)
	require.Equal(t, 1, len(assigned.Uids))
	uid2 := retrieveUids(t, assigned.Uids)[0]

	q := fmt.Sprintf(`{
		 me(func: uid(%s)) {
			 uid
			 friend {
				 uid
				 name
			 }
		 }
	 }`, uid1)

	resp, err := txn.Query(context.Background(), q)
	require.NoError(t, err)
	expectedResp := fmt.Sprintf(`{"me":[{"uid":"%s", "friend": [{"name": "Jan2", "uid":"%s"}]}]}`, uid1, uid2)
	require.JSONEq(t, expectedResp, string(resp.Json))
}

func TestSPStar2(t *testing.T) {
	op := &api.Operation{}
	op.DropAll = true
	require.NoError(t, dg.Alter(context.Background(), op))

	op = &api.Operation{}
	op.Schema = `friend: [uid] .`
	require.NoError(t, dg.Alter(context.Background(), op))

	// Add edge
	txn := dg.NewTxn()
	mu := &api.Mutation{}
	mu.SetJson = []byte(`{"name": "Manish", "friend": [{"name": "Jan"}]}`)
	assigned, err := txn.Mutate(context.Background(), mu)

	require.NoError(t, err)
	require.Equal(t, 2, len(assigned.Uids))

	uids := retrieveUids(t, assigned.Uids)
	uid1 := uids[0]
	uid2 := uids[1]
	q := fmt.Sprintf(`{
		 me(func: uid(%s)) {
			 uid
			 friend {
				 uid
				 name
			 }
		 }
	 }`, uid1)

	resp, err := txn.Query(context.Background(), q)
	require.NoError(t, err)
	expectedResp := fmt.Sprintf(`{"me":[{"uid":"%s", "friend": [{"name": "Jan", "uid":"%s"}]}]}`, uid1, uid2)
	require.JSONEq(t, expectedResp, string(resp.Json))

	// Delete S P *
	mu = &api.Mutation{}
	dgo.DeleteEdges(mu, uid1, "friend")
	assigned, err = txn.Mutate(context.Background(), mu)
	require.NoError(t, err)
	require.Equal(t, 0, len(assigned.Uids))

	resp, err = txn.Query(context.Background(), q)
	require.NoError(t, err)
	expectedResp = fmt.Sprintf(`{"me":[{"uid":"%s"}]}`, uid1)
	require.JSONEq(t, expectedResp, string(resp.Json))

	// Add edge
	mu = &api.Mutation{}
	mu.SetJson = []byte(fmt.Sprintf(`{"uid": "%s" ,"name": "Manish", "friend": [{"name": "Jan2"}]}`, uid1))
	assigned, err = txn.Mutate(context.Background(), mu)
	require.NoError(t, err)
	require.Equal(t, 1, len(assigned.Uids))
	uid3 := retrieveUids(t, assigned.Uids)[0]
	resp, err = txn.Query(context.Background(), q)
	require.NoError(t, err)
	expectedResp = fmt.Sprintf(`{"me":[{"uid":"%s", "friend": [{"name": "Jan2", "uid":"%s"}]}]}`,
		uid1, uid3)
	require.JSONEq(t, expectedResp, string(resp.Json))

	// Delete S P *
	mu = &api.Mutation{}
	dgo.DeleteEdges(mu, uid1, "friend")
	assigned, err = txn.Mutate(context.Background(), mu)
	require.NoError(t, err)
	require.Equal(t, 0, len(assigned.Uids))

	resp, err = txn.Query(context.Background(), q)
	require.NoError(t, err)
	expectedResp = fmt.Sprintf(`{"me":[{"uid":"%s"}]}`, uid1)
	require.JSONEq(t, expectedResp, string(resp.Json))

	// Add edge
	mu = &api.Mutation{}
	mu.SetJson = []byte(fmt.Sprintf(`{"uid": "%s" ,"name": "Manish", "friend": [{"name": "Jan3"}]}`, uid1))
	assigned, err = txn.Mutate(context.Background(), mu)
	require.NoError(t, err)
	require.Equal(t, 1, len(assigned.Uids))

	uid4 := retrieveUids(t, assigned.Uids)[0]
	resp, err = txn.Query(context.Background(), q)
	require.NoError(t, err)
	expectedResp = fmt.Sprintf(`{"me":[{"uid":"%s", "friend": [{"name": "Jan3", "uid":"%s"}]}]}`, uid1, uid4)
	require.JSONEq(t, expectedResp, string(resp.Json))
}

var (
	ctxb       = context.Background()
	countQuery = `
 query countAnswers($num: int) {
   me(func: eq(count(answer), $num)) {
	 uid
	 count(answer)
   }
 }
 `
)

func TestCountIndexConcurrentTxns(t *testing.T) {
	require.NoError(t, dg.DropAll())
	require.NoError(t, dg.SetupSchema("answer: [uid] @count ."))

	// Expected edge count of 0x100: 1
	txn0 := dg.NewTxn()
	mu := api.Mutation{SetNquads: []byte("<0x100> <answer> <0x200> .")}
	_, err := txn0.Mutate(ctxb, &mu)
	require.NoError(t, err)
	require.NoError(t, txn0.Commit(ctxb))

	// The following two mutations are in separate interleaved txns.
	txn1 := dg.NewTxn()
	mu = api.Mutation{SetNquads: []byte("<0x1> <answer> <0x2> .")}
	_, err = txn1.Mutate(ctxb, &mu)
	require.NoError(t, err)

	txn2 := dg.NewTxn()
	mu = api.Mutation{SetNquads: []byte("<0x1> <answer> <0x3> .")}
	_, err = txn2.Mutate(ctxb, &mu)
	require.NoError(t, err)

	require.NoError(t, txn1.Commit(ctxb))
	require.Error(t, txn2.Commit(ctxb),
		"the txn2 should be aborted due to concurrent update on the count index of	<0x01>")

	// retry the mutation
	txn3 := dg.NewTxn()
	_, err = txn3.Mutate(ctxb, &mu)
	require.NoError(t, err)
	require.NoError(t, txn3.Commit(ctxb))

	// Verify count queries
	txn := dg.NewReadOnlyTxn()
	vars := map[string]string{"$num": "1"}
	resp, err := txn.QueryWithVars(ctxb, countQuery, vars)
	require.NoError(t, err)
	js := string(resp.GetJson())
	require.JSONEq(t,
		`{"me": [{"count(answer)": 1, "uid": "0x100"}]}`,
		js)
	txn = dg.NewReadOnlyTxn()
	vars = map[string]string{"$num": "2"}
	resp, err = txn.QueryWithVars(ctxb, countQuery, vars)
	require.NoError(t, err)
	js = string(resp.GetJson())
	require.JSONEq(t,
		`{"me": [{"count(answer)": 2, "uid": "0x1"}]}`,
		js)
}

func TestCountIndexSerialTxns(t *testing.T) {
	require.NoError(t, dg.DropAll())
	require.NoError(t, dg.SetupSchema("answer: [uid] @count ."))

	// Expected Edge count of 0x100: 1
	txn0 := dg.NewTxn()
	mu := api.Mutation{SetNquads: []byte("<0x100> <answer> <0x200> .")}
	_, err := txn0.Mutate(ctxb, &mu)
	require.NoError(t, err)
	require.NoError(t, txn0.Commit(ctxb))

	// Expected edge count of 0x1: 2
	// This should NOT appear in the query result
	// The following two mutations are in serial txns.
	txn1 := dg.NewTxn()
	mu = api.Mutation{SetNquads: []byte("<0x1> <answer> <0x2> .")}
	_, err = txn1.Mutate(ctxb, &mu)
	require.NoError(t, err)
	require.NoError(t, txn1.Commit(ctxb))

	txn2 := dg.NewTxn()
	mu = api.Mutation{SetNquads: []byte("<0x1> <answer> <0x3> .")}
	_, err = txn2.Mutate(ctxb, &mu)
	require.NoError(t, err)
	require.NoError(t, txn2.Commit(ctxb))

	// Verify query
	txn := dg.NewReadOnlyTxn()
	vars := map[string]string{"$num": "1"}
	resp, err := txn.QueryWithVars(ctxb, countQuery, vars)
	require.NoError(t, err)
	js := string(resp.GetJson())
	require.JSONEq(t,
		`{"me": [{"count(answer)": 1, "uid": "0x100"}]}`,
		js)
	txn = dg.NewReadOnlyTxn()
	vars = map[string]string{"$num": "2"}
	resp, err = txn.QueryWithVars(ctxb, countQuery, vars)
	require.NoError(t, err)
	js = string(resp.GetJson())
	require.JSONEq(t,
		`{"me": [{"count(answer)": 2, "uid": "0x1"}]}`,
		js)
}

func TestCountIndexSameTxn(t *testing.T) {
	require.NoError(t, dg.DropAll())
	require.NoError(t, dg.SetupSchema("answer: [uid] @count ."))

	// Expected Edge count of 0x100: 1
	txn0 := dg.NewTxn()
	mu := api.Mutation{SetNquads: []byte("<0x100> <answer> <0x200> .")}
	_, err := txn0.Mutate(ctxb, &mu)
	require.NoError(t, err)
	require.NoError(t, txn0.Commit(ctxb))

	// Expected edge count of 0x1: 2
	// This should NOT appear in the query result
	// The following two mutations are in the same txn.
	txn1 := dg.NewTxn()
	mu = api.Mutation{SetNquads: []byte("<0x1> <answer> <0x2> .")}
	_, err = txn1.Mutate(ctxb, &mu)
	require.NoError(t, err)
	mu = api.Mutation{SetNquads: []byte("<0x1> <answer> <0x3> .")}
	_, err = txn1.Mutate(ctxb, &mu)
	require.NoError(t, err)
	require.NoError(t, txn1.Commit(ctxb))

	// Verify query
	txn := dg.NewReadOnlyTxn()
	vars := map[string]string{"$num": "1"}
	resp, err := txn.QueryWithVars(ctxb, countQuery, vars)
	require.NoError(t, err)
	js := string(resp.GetJson())
	require.JSONEq(t,
		`{"me": [{"count(answer)": 1, "uid": "0x100"}]}`,
		js)
	txn = dg.NewReadOnlyTxn()
	vars = map[string]string{"$num": "2"}
	resp, err = txn.QueryWithVars(ctxb, countQuery, vars)
	require.NoError(t, err)
	js = string(resp.GetJson())
	require.JSONEq(t,
		`{"me": [{"count(answer)": 2, "uid": "0x1"}]}`,
		js)
}

func TestConcurrentQueryMutate(t *testing.T) {
	require.NoError(t, dg.DropAll())
	require.NoError(t, dg.SetupSchema("name: string ."))
	txn := dg.NewTxn()
	defer func() { require.NoError(t, txn.Discard(context.Background())) }()

	// Do one query, so a new timestamp is assigned to the txn.
	q := `{me(func: uid(0x01)) { name }}`
	_, err := txn.Query(context.Background(), q)
	require.NoError(t, err)

	var wg sync.WaitGroup
	wg.Add(2)
	start := time.Now()
	go func() {
		defer wg.Done()
		for time.Since(start) < 5*time.Second {
			mu := &api.Mutation{}
			mu.SetJson = []byte(`{"uid": "0x01", "name": "manish"}`)
			_, err := txn.Mutate(context.Background(), mu)
			assert.Nil(t, err)
		}
	}()

	go func() {
		defer wg.Done()
		for time.Since(start) < 5*time.Second {
			_, err := txn.Query(context.Background(), q)
			require.NoError(t, err)
		}
	}()
	wg.Wait()
	t.Logf("Done\n")
}

func TestTxnDiscardBeforeCommit(t *testing.T) {
	require.NoError(t, dg.DropAll())
	require.NoError(t, dg.SetupSchema("name: string ."))

	txn := dg.NewTxn()
	mu := &api.Mutation{
		SetNquads: []byte(`_:1 <name> "abc" .`),
	}
	_, err := txn.Mutate(context.Background(), mu)
	require.NoError(t, err, "unable to mutate")

	err = txn.Discard(context.Background())
	// Since client is discarding this transaction server should not return an error.
	require.NoError(t, err)
}
