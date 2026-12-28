//go:build gql_experiment

/*
 * SPDX-License-Identifier: Apache-2.0
 */

package ferry

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/metadata"

	"github.com/dgraph-io/dgo/v250/protos/api"
	"github.com/dgraph-io/dgraph/v25/dgraph/cmd/alpha/gql/bookstore"
	"github.com/dgraph-io/dgraph/v25/dgraph/cmd/alpha/gql/city"
	"github.com/dgraph-io/dgraph/v25/dgraph/cmd/alpha/gql/europe"
	"github.com/dgraph-io/dgraph/v25/dgraph/cmd/alpha/gql/internal/guide"
	"github.com/dgraph-io/dgraph/v25/dgraphapi"
)

// TestGQLExamples tests all fifteen questions against real Dgraph records.
// A reader should see every route, count and caller on the sample graph.
// Check the complete table so a plausible total cannot hide the wrong paths.
func TestGQLExamples(t *testing.T) {
	runFerryCluster(t, func(_, _ func()) func() {
		db := ferryDB(t)
		root := httpUser(t, dgraphapi.DefaultUser, dgraphapi.DefaultPassword, 0)
		for _, f := range []guide.Fixture{city.Guide(), europe.Guide(), bookstore.Guide()} {
			t.Run(f.Name, func(t *testing.T) {
				ns, err := root.AddNamespace()
				require.NoError(t, err)
				require.NotZero(t, ns)
				graph := loadGuide(t, db, ns, f)
				for _, ex := range f.Examples {
					t.Run(ex.Name, func(t *testing.T) {
						got, err := graph.Run(t.Context(), ex.Query)
						require.NoError(t, err)
						require.Equal(t, ex.Want.Columns, got.Columns)
						if ex.Ordered {
							require.Equal(t, ex.Want.Rows, got.Rows)
						} else {
							require.ElementsMatch(t, ex.Want.Rows, got.Rows)
						}
						output, err := json.Marshal(got)
						require.NoError(t, err)
						t.Logf("GQL %s/%s %s", f.Name, ex.Name, output)
					})
				}
			})
		}
		return nil
	})
}

// Each test namespace has a single writer during setup. Read the fixed
// selection again as a limited user. Never evaluate a silently pruned graph
// or pass the setup administrator's records to the interpreter.
func loadGuide(t *testing.T, db api.DgraphClient, ns uint64, f guide.Fixture) *guide.Graph {
	t.Helper()
	admin := httpUser(t, dgraphapi.DefaultUser, dgraphapi.DefaultPassword, ns)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	as := func(token string) context.Context { return metadata.AppendToOutgoingContext(ctx, "accessJwt", token) }
	setup := as(admin.AccessJwt)
	_, err := db.Alter(setup, &api.Operation{Schema: f.Schema})
	require.NoError(t, err)
	data, err := f.NQuads()
	require.NoError(t, err)
	write, err := db.Query(setup, &api.Request{CommitNow: true, Mutations: []*api.Mutation{{SetNquads: []byte(data)}}})
	require.NoError(t, err)
	require.NotZero(t, write.Txn.CommitTs)
	read := func(ctx context.Context) []byte {
		response, err := db.Query(ctx, &api.Request{Query: f.Selection, ReadOnly: true})
		require.NoError(t, err)
		require.GreaterOrEqual(t, response.Txn.StartTs, write.Txn.CommitTs)
		return response.Json
	}
	inventory := read(setup)
	token := verifiedReader(t, admin, ns, "reader", f.Fields, f.Fields...)
	records := read(as(token))
	require.JSONEq(t, string(inventory), string(records))
	graph, err := f.Model.Decode(records)
	require.NoError(t, err)
	return graph
}
