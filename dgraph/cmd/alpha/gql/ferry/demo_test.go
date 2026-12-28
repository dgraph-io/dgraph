//go:build gql_experiment

/*
 * SPDX-License-Identifier: Apache-2.0
 */

package ferry

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/metadata"

	"github.com/dgraph-io/dgo/v250/protos/api"
	"github.com/dgraph-io/dgraph/v25/dgraphapi"
	"github.com/dgraph-io/dgraph/v25/gql"
	"github.com/dgraph-io/dgraph/v25/worker"
	"github.com/dgraph-io/dgraph/v25/x"
)

const (
	deskQuery = "MATCH (p:Passenger)-[:BOOKED]->(s:Sailing) RETURN s"
	deskURL   = "http://127.0.0.1:8080/gql"
)

func postFerry(t *testing.T, jwt, text string, code int, change ...func(*http.Request)) []byte {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, deskURL, strings.NewReader(text))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "text/plain")
	if jwt != "" {
		req.Header.Set("X-Dgraph-AccessToken", jwt)
	}
	for _, f := range change {
		f(req)
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.Equal(t, code, resp.StatusCode, "unexpected status")
	require.True(t, json.Valid(data))
	if code != 200 {
		var problem ferryError
		decoder := json.NewDecoder(strings.NewReader(string(data)))
		decoder.DisallowUnknownFields()
		require.True(t, decoder.Decode(&problem) == nil && problem.Category != "")
	}
	return data
}

// runFerryChecks tests the Alpha route with real accounts and booking data.
// The desk must print F1 once and F2 twice, and refuse a visitor without access.
func runFerryChecks(t *testing.T, stopZero, startZero func()) uint64 {
	var active atomic.Pointer[ferrySnapshot]
	var tasks atomic.Int64
	http.HandleFunc("/gql", func(w http.ResponseWriter, r *http.Request) {
		ctx := gql.ObserveTasks(r.Context(), func(context.Context) { tasks.Add(1) })
		active.Load().ServeHTTP(w, r.WithContext(ctx))
	})
	root := httpUser(t, dgraphapi.DefaultUser, dgraphapi.DefaultPassword, x.RootNamespace)
	db := ferryDB(t)
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	ctx = metadata.AppendToOutgoingContext(ctx, "accessJwt", root.AccessJwt)
	desk := clerk(t, root, 0, "desk", "dgraph.type", "booked")
	limited := clerk(t, root, 0, "visitor", "dgraph.type")
	blind := clerk(t, root, 0, "blind", "booked")
	backup := clerk(t, root, 0, "backup", "dgraph.type", "booked")
	other, foreignNS := otherDesk(t, root, db)
	require.NoError(t, root.UpdateGQLSchema("type Beacon { id: ID! name: String! }"))
	_, err := db.Alter(ctx, &api.Operation{Schema: "booked: [uid] ."})
	require.NoError(t, err)
	write, err := db.Query(ctx, &api.Request{CommitNow: true, Mutations: []*api.Mutation{{SetNquads: []byte(`
_:Light <dgraph.type> "Beacon" .
_:Light <Beacon.name> "Pier" .
_:Jo <dgraph.type> "Passenger" .
_:Sam <dgraph.type> "Passenger" .
_:F1 <dgraph.type> "Sailing" .
_:F2 <dgraph.type> "Sailing" .
_:Jo <booked> _:F1 .
_:Jo <booked> _:F2 .
_:Sam <booked> _:F2 .
`)}}})
	require.NoError(t, err)
	u := write.Uids
	want := map[string][]string{u["Jo"]: {u["F1"], u["F2"]}, u["Sam"]: {u["F2"]}}
	require.Eventually(t, func() bool {
		return worker.AclCachePtr.CanReadGQL(0, []string{"desk-readers"}, "booked")
	}, 10*time.Second, 100*time.Millisecond)
	t.Log("Preparing the isolated ticket desk")
	s, why := prepareFerry(ctx, db, 0, write.Txn.CommitTs, want, "desk", "visitor", "blind", "backup")
	require.Empty(t, why)
	checkUnavailableSetup(t, desk, write.Txn.CommitTs, want)
	checkFrontends(t, root)
	postFerry(t, desk, deskQuery, 503)
	active.Store(s)
	defer active.Store(nil)
	data := postFerry(t, desk, deskQuery, 200)
	var table ferryTable
	require.NoError(t, json.Unmarshal(data, &table))
	require.ElementsMatch(t, [][1]string{{u["F1"]}, {u["F2"]}, {u["F2"]}}, table.Rows)
	require.Equal(t, []string{"s"}, table.Columns)
	checkFrontends(t, root)
	checkFerryRequests(t, desk, limited, u, &tasks)
	for _, jwt := range []string{limited, blind, other, root.AccessJwt} {
		postFerry(t, jwt, deskQuery, 403)
	}
	checkFerryControl(t, root, &active, s, desk, backup)
	checkFerryCancellation(t, s, desk)
	checkStalledUpload(t, s, desk)
	t.Log("Jo/F1, Jo/F2, Sam/F2 returned three tickets. Visitor denied.")
	active.Store(nil)
	_, err = db.Alter(ctx, &api.Operation{DropAttr: "booked"})
	require.NoError(t, err)
	require.False(t, ferrySchema(ctx, 0, gql.BookingMapping()))
	active.Store(s)
	postFerry(t, desk, deskQuery, 503)
	active.Store(nil)
	_, err = db.Alter(ctx, &api.Operation{Schema: "booked: string ."})
	require.NoError(t, err)
	require.False(t, ferrySchema(ctx, 0, gql.BookingMapping()))
	closed, reason := prepareFerry(ctx, db, 0, write.Txn.CommitTs, want, "desk")
	require.True(t, closed == nil && reason == "mapping")
	t.Run("limits", func(t *testing.T) { checkFerryLimits(t, root, db, &active, stopZero, startZero) })
	t.Run("matrix", func(t *testing.T) { checkFerryMatrix(t, root, db, &active) })
	return foreignNS
}
