//go:build gql_experiment

/*
 * SPDX-License-Identifier: Apache-2.0
 */

package ferry

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/metadata"

	"github.com/dgraph-io/dgo/v250/protos/api"
	"github.com/dgraph-io/dgraph/v25/acl"
	"github.com/dgraph-io/dgraph/v25/dgraphapi"
	"github.com/dgraph-io/dgraph/v25/gql"
	"github.com/dgraph-io/dgraph/v25/worker"
	"github.com/dgraph-io/dgraph/v25/x"
)

func checkFixedRejection(t *testing.T, query string, problem *ferryError) {
	t.Helper()
	require.NotNil(t, problem)
	switch {
	case strings.HasPrefix(query, "MATCH p ="):
		// The fixed read expects an opening parenthesis before any binding.
		require.Equal(t, ferryError{Category: "syntax", Line: 1, Column: 7}, *problem)
	case strings.HasPrefix(query, "MATCH (:"):
		// An anonymous node has no source variable before the colon.
		require.Equal(t, ferryError{Category: "syntax", Line: 1, Column: 8}, *problem)
	default:
		require.Equal(t, "unsupported", problem.Category)
	}
}

const streetQuery = "MATCH (a:Address)-[:ON_STREET]->(s:Street) RETURN s"

type walkthrough struct {
	mapping, other                  gql.Mapping
	statement, unsupported, renamed string
	nodes                           string
	pairs                           [][2]string
	sources, destinations           []string
}

func walkthroughFor(example string) (walkthrough, bool) {
	switch example {
	case "ferry":
		return walkthrough{
			mapping: gql.BookingMapping(), other: gql.StreetMapping(),
			statement: deskQuery, unsupported: streetQuery,
			renamed: "MATCH (guest:Passenger)-[:BOOKED]->(item:Sailing) RETURN item",
			nodes: `_:Jo <dgraph.type> "Passenger" .
_:Sam <dgraph.type> "Passenger" .
_:F1 <dgraph.type> "Sailing" .
_:F2 <dgraph.type> "Sailing" .`,
			pairs:   [][2]string{{"Jo", "F1"}, {"Jo", "F2"}, {"Sam", "F2"}},
			sources: []string{"Jo", "Sam"}, destinations: []string{"F1", "F2", "F2"},
		}, true
	case "street":
		return walkthrough{
			mapping: gql.StreetMapping(), other: gql.BookingMapping(),
			statement: streetQuery, unsupported: deskQuery,
			renamed: "MATCH (stop:Address)-[:ON_STREET]->(item:Street) RETURN item",
			nodes: `_:Library <dgraph.type> "Address" .
_:Clinic <dgraph.type> "Address" .
_:Depot <dgraph.type> "Address" .
_:CedarLane <dgraph.type> "Street" .`,
			pairs:   [][2]string{{"Library", "CedarLane"}, {"Clinic", "CedarLane"}},
			sources: []string{"Library", "Clinic", "Depot"}, destinations: []string{"CedarLane", "CedarLane"},
		}, true
	}
	return walkthrough{}, false
}

// TestFerryMappings tests which statements and storage names belong together.
// A delivery planner must not see bookings by changing one name. Only a complete
// approved mapping can select a query and its unfiltered link inventory.
func TestFerryMappings(t *testing.T) {
	for _, name := range []string{"", "other", "Street"} {
		_, ok := walkthroughFor(name)
		require.False(t, ok)
	}
	for _, name := range []string{"ferry", "street"} {
		w, ok := walkthroughFor(name)
		require.True(t, ok)
		stmt, problem := parseFerry(w.renamed, w.mapping)
		require.Nil(t, problem)
		require.Equal(t, "item", stmt.target)
		for _, bad := range append(guideStatements(), w.unsupported,
			strings.Replace(w.statement, w.mapping.Source, w.other.Source, 1),
			strings.Replace(w.statement, w.mapping.Relationship, w.other.Relationship, 1),
			strings.Replace(w.statement, w.mapping.Target, w.other.Target, 1)) {
			_, problem := parseFerry(bad, w.mapping)
			checkFixedRejection(t, bad, problem)
		}
		query := inventoryQuery(w.mapping)
		require.Contains(t, query, "has("+w.mapping.Predicate+")")
		require.Contains(t, query, w.mapping.Selection())
		mixed := w.mapping
		mixed.Predicate = w.other.Predicate
		for _, invalid := range []gql.Mapping{{}, mixed} {
			require.Empty(t, invalid.Selection())
			require.Empty(t, inventoryQuery(invalid))
			_, problem := parseFerry(w.statement, invalid)
			require.NotNil(t, problem)
		}
	}
}

func (w walkthrough) checkReaders(t *testing.T, s *ferrySnapshot, tokens map[string]string,
	ids map[string]string, tasks *atomic.Int64, names []string) {
	t.Helper()
	verify := watchFerryDiagnostics(t)
	var want []string
	for _, name := range names {
		require.NotEmpty(t, ids[name])
		want = append(want, ids[name])
	}
	before := tasks.Load()
	for column, text := range map[string]string{"s": w.statement, "item": w.renamed} {
		got, valid := singleColumn(postFerry(t, tokens["desk"], text, 200), column)
		require.True(t, valid)
		require.ElementsMatch(t, want, got)
	}
	start := tasks.Load()
	require.Greater(t, start, before)
	for _, user := range []string{"visitor", "blind", "other", "private"} {
		var denied ferryError
		require.NoError(t, json.Unmarshal(postFerry(t, tokens[user], w.statement, 403), &denied))
		require.Equal(t, "access", denied.Category)
	}
	var problem ferryError
	require.NoError(t, json.Unmarshal(postFerry(t, tokens["desk"], w.unsupported, 400), &problem))
	require.Equal(t, "unsupported", problem.Category)
	require.Positive(t, problem.Column)
	for _, query := range guideStatements() {
		var denied ferryError
		require.NoError(t, json.Unmarshal(postFerry(t, tokens["desk"], query, 400), &denied))
		checkFixedRejection(t, query, &denied)
	}
	require.Equal(t, start, tasks.Load(), "denied or unsupported read reached the worker")
	markers := append(guideStatements(), w.statement, w.renamed, w.unsupported, "passengers(func:")
	for _, id := range ids {
		markers = append(markers, id)
	}
	for _, token := range tokens {
		markers = append(markers, token)
	}
	verify(markers...)
	t.Logf("Walkthrough s = %v (fixture names, any order), visitor 403 access, "+
		"other statement 400 unsupported at %d,%d", names, problem.Line, problem.Column)
	if len(names) > 0 {
		checkReadCancellation(t, s, tokens["desk"], w.statement)
	}
}

// Verify each reader's effective grants before relying on any 403 response.
// A login alone does not establish that the ACL cache has seen the new grants.
func (w walkthrough) readers(t *testing.T, admin *dgraphapi.HTTPClient) map[string]string {
	t.Helper()
	link := w.mapping.Predicate
	grants := map[string][]string{
		"desk": {"dgraph.type", link}, "visitor": {"dgraph.type"}, "blind": {link},
		"other": {"dgraph.type", w.other.Predicate}, "private": {"dgraph.type", link},
	}
	tokens := make(map[string]string)
	for user, predicates := range grants {
		tokens[user] = verifiedReader(t, admin, 0, user,
			[]string{"dgraph.type", link, w.other.Predicate}, predicates...)
	}
	return tokens
}

func verifiedReader(t *testing.T, admin *dgraphapi.HTTPClient, tenant uint64, user string,
	fields []string, predicates ...string) string {
	t.Helper()
	token := clerk(t, admin, tenant, user, predicates...)
	r := httptest.NewRequest("POST", "/gql", nil)
	r.Header.Set("X-Dgraph-AccessToken", token)
	ctx, who, ns := ferryIdentity(t.Context(), r)
	require.Equal(t, user, who)
	require.Equal(t, tenant, ns)
	groups := x.PrincipalFrom(ctx).Groups
	require.False(t, x.IsSuperAdmin(groups))
	require.Contains(t, groups, user+"-readers")
	require.Eventually(t, func() bool {
		if !worker.AclCachePtr.Loaded() {
			return false
		}
		for _, pred := range fields {
			granted := worker.AclCachePtr.AuthorizePredicate(groups, x.NamespaceAttr(ns, pred), acl.Read) == nil
			if granted != slices.Contains(predicates, pred) {
				return false
			}
		}
		return true
	}, 10*time.Second, 50*time.Millisecond, "waiting for %s's exact grants", user)
	return token
}

// runFerryWalkthrough tests the real HTTP client against one fixed mapping.
// A new developer can compare an empty result with a refusal, then confirm
// repeated destinations after a fresh setup without displaying credentials.
func runFerryWalkthrough(t *testing.T, example string) func() {
	t.Helper()
	w, ok := walkthroughFor(example)
	require.True(t, ok, "set DGRAPH_GQL_EXAMPLE to ferry or street")
	db := ferryDB(t)
	admin := httpUser(t, dgraphapi.DefaultUser, dgraphapi.DefaultPassword, 0)
	ctx, cancel := context.WithTimeout(t.Context(), 150*time.Second)
	defer cancel()
	ctx = metadata.AppendToOutgoingContext(ctx, "accessJwt", admin.AccessJwt)
	link := w.mapping.Predicate
	tokens := w.readers(t, admin)
	var active atomic.Pointer[ferrySnapshot]
	var tasks atomic.Int64
	http.HandleFunc("/gql", func(rw http.ResponseWriter, r *http.Request) {
		req := gql.ObserveTasks(r.Context(), func(context.Context) { tasks.Add(1) })
		active.Load().ServeHTTP(rw, r.WithContext(req))
	})
	write := func(data string) *api.Response {
		res, err := db.Query(ctx, &api.Request{CommitNow: true, Mutations: []*api.Mutation{{SetNquads: []byte(data)}}})
		require.NoError(t, err)
		return res
	}
	// The wrong cardinality must keep the route closed, even before adding links.
	_, err := db.Alter(ctx, &api.Operation{Schema: link + ": uid ."})
	require.NoError(t, err)
	nodes := write(w.nodes)
	invalid, why := prepareMappedRead(ctx, db, 0, nodes.Txn.CommitTs, w.mapping, nil, "desk")
	require.Nil(t, invalid)
	require.Equal(t, "mapping", why)
	postFerry(t, tokens["desk"], w.statement, 503)
	_, err = db.Alter(ctx, &api.Operation{Schema: link + ": [uid] ."})
	require.NoError(t, err)
	ids := nodes.Uids
	expected := make(map[string][]string)
	for _, name := range w.sources {
		require.NotEmpty(t, ids[name])
		expected[ids[name]] = nil
	}
	check := func(commit uint64, names []string) {

		snapshot, why := prepareMappedRead(ctx, db, 0, commit, w.mapping, expected, "desk", "visitor", "blind", "other")
		require.Empty(t, why)
		active.Store(snapshot)
		defer active.Store(nil)
		w.checkReaders(t, snapshot, tokens, ids, &tasks, names)
	}
	check(nodes.Txn.CommitTs, nil)
	var links strings.Builder
	for _, pair := range w.pairs {
		source, target := ids[pair[0]], ids[pair[1]]
		require.NotEmpty(t, target)
		fmt.Fprintf(&links, "<%s> <%s> <%s> .\n", source, link, target)
		expected[source] = append(expected[source], target)
	}
	if example == "street" {
		// The depot is an address, not a street. This third link must be
		// counted during setup but excluded from the delivery list.
		fmt.Fprintf(&links, "<%s> <on_street> <%s> .\n", ids["Library"], ids["Depot"])
	}
	check(write(links.String()).Txn.CommitTs, w.destinations)
	if example == "street" {
		w.checkStreetLimit(t, admin, db)
		postFerry(t, tokens["desk"], streetQuery, 503)
	}
	return func() {
		counts := map[ferryEvent]int{}
		for _, e := range ferryEvents(t) {
			counts[e]++
		}
		want := map[ferryEvent]int{
			{User: "desk", Status: "OK"}: 4, {User: "desk", Status: "Bad Request"}: 2 * (1 + len(guideStatements())),
			{User: "desk", Status: "Request Timeout"}:     5,
			{User: "desk", Status: "Service Unavailable"}: 1,
		}
		for _, user := range []string{"visitor", "blind", "other", "private"} {
			want[ferryEvent{User: user, Status: "Forbidden"}] = 2
		}
		if example == "street" {
			want[ferryEvent{User: "desk", Status: "Service Unavailable"}]++
		}
		require.Equal(t, want, counts)
	}
}

// checkStreetLimit tests a hidden workload. A planner might expect an empty
// result, but 1,001 links still exceed the allowed work. Keep the route shut.
func (w walkthrough) checkStreetLimit(t *testing.T, root *dgraphapi.HTTPClient, db api.DgraphClient) {
	t.Helper()
	ns, err := root.AddNamespace()
	require.NoError(t, err)
	require.NotZero(t, ns)
	admin := httpUser(t, dgraphapi.DefaultUser, dgraphapi.DefaultPassword, ns)
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	ctx = metadata.AppendToOutgoingContext(ctx, "accessJwt", admin.AccessJwt)
	_, err = db.Alter(ctx, &api.Operation{Schema: "on_street: [uid] ."})
	require.NoError(t, err)
	var data strings.Builder
	data.WriteString("_:Library <dgraph.type> \"Address\" .\n")
	for i := range 1001 {
		fmt.Fprintf(&data, "_:Library <on_street> _:Other%d .\n", i)
	}
	res, err := db.Query(ctx, &api.Request{CommitNow: true,
		Mutations: []*api.Mutation{{SetNquads: []byte(data.String())}},
	})
	require.NoError(t, err)
	require.Len(t, res.Uids, 1002)

	snapshot, why := prepareMappedRead(ctx, db, ns, res.Txn.CommitTs, w.mapping,
		map[string][]string{res.Uids["Library"]: nil}, "desk")
	require.Nil(t, snapshot)
	require.Equal(t, "links", why)
}
