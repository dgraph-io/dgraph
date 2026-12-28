//go:build gql_experiment

/*
 * SPDX-License-Identifier: Apache-2.0
 */

package ferry

import (
	"encoding/json"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/metadata"

	"github.com/dgraph-io/dgo/v250/protos/api"
	"github.com/dgraph-io/dgraph/v25/dgraphapi"
	"github.com/dgraph-io/dgraph/v25/gql"
	"github.com/dgraph-io/dgraph/v25/worker"
)

// otherDesk gives another company a matching booking and a clerk with the
// same name. Signing in there must never reveal the first company's bookings.
func otherDesk(t *testing.T, root *dgraphapi.HTTPClient, db api.DgraphClient) (string, uint64) {
	t.Helper()
	ns, err := root.AddNamespace()
	require.NoError(t, err)
	require.Positive(t, ns)
	admin := httpUser(t, dgraphapi.DefaultUser, dgraphapi.DefaultPassword, ns)
	token := clerk(t, admin, ns, "desk", "dgraph.type", "booked")
	ctx := metadata.AppendToOutgoingContext(t.Context(), "accessJwt", admin.AccessJwt)
	require.False(t, ferrySchema(ctx, ns, gql.BookingMapping()))
	_, err = db.Alter(ctx, &api.Operation{Schema: "booked: [uid] ."})
	require.NoError(t, err)
	write, err := db.Query(ctx, &api.Request{CommitNow: true, Mutations: []*api.Mutation{{SetNquads: []byte(`
_:Mel <dgraph.type> "Passenger" .
_:F3 <dgraph.type> "Sailing" .
_:Mel <booked> _:F3 .
`)}}})
	require.NoError(t, err)
	require.NotEmpty(t, write.Uids["F3"])
	return token, ns
}

// checkFrontends tests ordinary clients before and after activation.
// The harbor app must still find the same beacon through DQL and GraphQL.
func checkFrontends(t *testing.T, admin *dgraphapi.HTTPClient) {
	t.Helper()
	dql, err := admin.PostDqlQuery(`{ beacons(func:type(Beacon)){ name: Beacon.name } }`)
	require.NoError(t, err)
	var output struct{ Data json.RawMessage }
	require.NoError(t, json.Unmarshal(dql, &output))
	require.JSONEq(t, `{"beacons":[{"name":"Pier"}]}`, string(output.Data))
	gql, err := admin.RunGraphqlQuery(dgraphapi.GraphQLParams{Query: "{ queryBeacon { name } }"}, false)
	require.NoError(t, err)
	require.JSONEq(t, `{"queryBeacon":[{"name":"Pier"}]}`, string(gql))
}

// checkFerryControl tests permission changes after admission. The backup
// clerk's next print must be refused once the grant disappears, even though
// the original clerk still sees all three tickets at the same timestamp.
func checkFerryControl(t *testing.T, root *dgraphapi.HTTPClient, active *atomic.Pointer[ferrySnapshot],
	s *ferrySnapshot, desk, backup string) {
	t.Helper()
	defer active.Store(s)
	noIDs := *s
	noIDs.disclose = nil
	active.Store(&noIDs)
	postFerry(t, desk, deskQuery, 403)
	broken := *s
	broken.hash = "invalid"
	active.Store(&broken)
	postFerry(t, desk, deskQuery, 503)
	absent := *s
	absent.ts = 0
	active.Store(&absent)
	postFerry(t, desk, deskQuery, 503)
	active.Store(s)
	worker.ResetAclCache()
	postFerry(t, desk, deskQuery, 403)
	require.False(t, worker.AclCachePtr.Loaded())
	worker.AclCachePtr.Set()
	postFerry(t, backup, deskQuery, 200)
	changed := make(chan bool, 1)
	paused := *s
	paused.testStage = func(stage string) {
		if stage != "parse" {
			return
		}
		_, err := root.UpdateGroup("backup-readers", nil, []string{"booked"})
		end := time.Now().Add(3 * time.Second)
		for time.Now().Before(end) {
			if !worker.AclCachePtr.CanReadGQL(s.ns, []string{"backup-readers"}, "booked") {
				changed <- err == nil
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		changed <- false
	}
	active.Store(&paused)
	postFerry(t, backup, deskQuery, 403)
	require.True(t, <-changed)
	active.Store(s)
	postFerry(t, backup, deskQuery, 403)
	postFerry(t, desk, deskQuery, 200)
}
