//go:build gql_experiment || gql_clients

/*
 * SPDX-License-Identifier: Apache-2.0
 */

package ferry

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/dgraph-io/dgo/v250/protos/api"
	"github.com/dgraph-io/dgraph/v25/acl"
	"github.com/dgraph-io/dgraph/v25/dgraphapi"
	"github.com/dgraph-io/dgraph/v25/testutil"
	"github.com/dgraph-io/dgraph/v25/worker"
	"github.com/dgraph-io/dgraph/v25/x"
)

func httpUser(t *testing.T, name, password string, ns uint64) *dgraphapi.HTTPClient {
	t.Helper()
	h, err := dgraphapi.GetHttpClient("127.0.0.1:8080", "127.0.0.1:6080")
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		return h.LoginIntoNamespace(name, password, ns) == nil && h.AccessJwt != ""
	}, 30*time.Second, 250*time.Millisecond, "waiting for test user")
	return h
}

func ferryUser(t *testing.T, admin *dgraphapi.HTTPClient, ns uint64, name string, rules []dgraphapi.AclRule) string {
	t.Helper()
	pw := rand.Text()
	_, err := admin.CreateUser(name, pw)
	require.NoError(t, err)
	group := name + "-readers"
	_, err = admin.CreateGroupWithRules(group, rules)
	require.NoError(t, err)
	require.NoError(t, admin.AddUserToGroup(name, group))
	return httpUser(t, name, pw, ns).AccessJwt
}

func clerk(t *testing.T, admin *dgraphapi.HTTPClient, ns uint64, name string, preds ...string) string {
	t.Helper()
	var rules []dgraphapi.AclRule
	for _, p := range preds {
		rules = append(rules, dgraphapi.AclRule{Predicate: p, Permission: acl.Read.Code})
	}
	return ferryUser(t, admin, ns, name, rules)
}

func bookingAgent(t *testing.T, admin *dgraphapi.HTTPClient, ns uint64, name, field string) string {
	t.Helper()
	token := ferryUser(t, admin, ns, name, []dgraphapi.AclRule{
		{Predicate: "dgraph.type", Permission: acl.Read.Code},
		{Predicate: field, Permission: acl.Read.Code | acl.Write.Code},
	})
	require.Eventually(t, func() bool {
		groups := []string{name + "-readers"}
		return worker.AclCachePtr.AuthorizePredicate(groups, x.NamespaceAttr(ns, field), acl.Write) == nil
	}, 10*time.Second, 50*time.Millisecond)
	return token
}

func ferryDB(t *testing.T) api.DgraphClient {
	t.Helper()
	conn, err := grpc.NewClient("127.0.0.1:9080", grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	return api.NewDgraphClient(conn)
}

func harborFixture(t *testing.T, db api.DgraphClient) (string, string, string, string) {
	t.Helper()
	root := httpUser(t, dgraphapi.DefaultUser, dgraphapi.DefaultPassword, 0)
	ns, err := root.AddNamespace()
	require.NoError(t, err)
	require.NotZero(t, ns)
	admin := httpUser(t, dgraphapi.DefaultUser, dgraphapi.DefaultPassword, ns)
	key := rand.Text() + rand.Text()
	const beacon = `type Beacon @auth(
		query: { rule: "{$ROLE: { eq: \"Operator\" }}" }
		update: { rule: "{$ROLE: { eq: \"Operator\" }}" }
	) { id: ID! name: String! }
# Dgraph.Authorization {"VerificationKey":"%s","Header":"X-Test-Auth","Namespace":"harbor","Algo":"HS256"}`
	require.NoError(t, admin.UpdateGQLSchema(fmt.Sprintf(beacon, key)))
	editor := bookingAgent(t, admin, ns, "operator", "Beacon.name")
	guest := clerk(t, admin, ns, "visitor", "dgraph.type")
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	as := func(token string) context.Context { return metadata.AppendToOutgoingContext(ctx, "accessJwt", token) }
	write := func(token, change string) (*api.Response, error) {
		return db.Query(as(token), &api.Request{CommitNow: true, Mutations: []*api.Mutation{{SetNquads: []byte(change)}}})
	}
	seed, err := write(admin.AccessJwt, "_:b <dgraph.type> \"Beacon\" .\n_:b <Beacon.name> \"Pier\" .")
	require.NoError(t, err)
	id := seed.Uids["b"]
	require.NotEmpty(t, id)
	return editor, guest, key, id
}

// checkFerryClients tests the same harbor changes with the GQL hook enabled or disabled.
// A beacon renamed through one client must have its new name in the other.
// Both the database grants and the app's role rules matter to the operator.
func checkFerryClients(t *testing.T) {
	t.Helper()
	db := ferryDB(t)
	editor, guest, key, id := harborFixture(t, db)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	as := func(token string) context.Context { return metadata.AppendToOutgoingContext(ctx, "accessJwt", token) }
	write := func(token, change string) (*api.Response, error) {
		return db.Query(as(token), &api.Request{CommitNow: true, Mutations: []*api.Mutation{{SetNquads: []byte(change)}}})
	}
	read := func(token, want string) {
		t.Helper()
		const query = `{ lights(func:type(Beacon)) { uid name: Beacon.name } }`
		res, err := db.Query(as(token), &api.Request{ReadOnly: true, Query: query})
		require.NoError(t, err)
		require.JSONEq(t, want, string(res.Json))
	}
	graph := func(role, query string) dgraphapi.GraphQLResponse {
		t.Helper()
		auth := testutil.AuthMeta{PublicKey: key, Namespace: "harbor", Algo: "HS256", AuthVars: map[string]any{"ROLE": role}}
		jwt, err := auth.GetSignedToken("", time.Minute)
		require.NoError(t, err)
		data, err := json.Marshal(dgraphapi.GraphQLParams{Query: query})
		require.NoError(t, err)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://127.0.0.1:8080/graphql", bytes.NewReader(data))
		require.NoError(t, err)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Dgraph-AccessToken", editor)
		req.Header.Set("X-Test-Auth", jwt)
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		defer resp.Body.Close()
		require.Equal(t, 200, resp.StatusCode)
		var got dgraphapi.GraphQLResponse
		require.NoError(t, json.NewDecoder(resp.Body).Decode(&got))
		return got
	}
	check := func(role, query, want string) {
		t.Helper()
		got := graph(role, query)
		require.Empty(t, got.Errors)
		require.JSONEq(t, want, string(got.Data))
	}
	const get = `{ queryBeacon { name } }`
	const set = `mutation { updateBeacon(input: {filter: {id: [%q]}, set: {name: %q}}) { numUids beacon { name } } }`
	read(editor, fmt.Sprintf(`{"lights":[{"uid":%q,"name":"Pier"}]}`, id))
	read(guest, fmt.Sprintf(`{"lights":[{"uid":%q}]}`, id))
	check("Operator", get, `{"queryBeacon":[{"name":"Pier"}]}`)
	check("Visitor", get, `{"queryBeacon":[]}`)
	_, err := write(guest, fmt.Sprintf(`<%s> <Beacon.name> "Hidden" .`, id))
	require.Equal(t, codes.PermissionDenied, status.Code(err))
	check("Visitor", fmt.Sprintf(set, id, "Hidden"), `{"updateBeacon":{"numUids":0,"beacon":[]}}`)
	read(editor, fmt.Sprintf(`{"lights":[{"uid":%q,"name":"Pier"}]}`, id))
	_, err = write(editor, fmt.Sprintf(`<%s> <Beacon.name> "Jetty" .`, id))
	require.NoError(t, err)
	check("Operator", get, `{"queryBeacon":[{"name":"Jetty"}]}`)
	check("Operator", fmt.Sprintf(set, id, "Bay"), `{"updateBeacon":{"numUids":1,"beacon":[{"name":"Bay"}]}}`)
	bad := graph("Operator", `{ queryBeacon { unknown } }`)
	require.NotEmpty(t, bad.Errors)
	require.Contains(t, bad.Errors.Error(), "unknown")
	read(editor, fmt.Sprintf(`{"lights":[{"uid":%q,"name":"Bay"}]}`, id))
	check("Operator", get, `{"queryBeacon":[{"name":"Bay"}]}`)
	t.Log("DQL and GraphQL saw Pier, Jetty and Bay, both refused the visitor's changes")
}
