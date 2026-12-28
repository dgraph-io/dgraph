//go:build gql_experiment

/*
 * SPDX-License-Identifier: Apache-2.0
 */

package ferry

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/metadata"

	"github.com/dgraph-io/dgo/v250/protos/api"
	"github.com/dgraph-io/dgraph/v25/dgraph/cmd/alpha/gql/bookstore"
	"github.com/dgraph-io/dgraph/v25/dgraph/cmd/alpha/gql/city"
	"github.com/dgraph-io/dgraph/v25/dgraph/cmd/alpha/gql/europe"
	"github.com/dgraph-io/dgraph/v25/dgraph/cmd/alpha/gql/internal/fixture"
	"github.com/dgraph-io/dgraph/v25/dgraphapi"
	"github.com/dgraph-io/dgraph/v25/worker"
)

// Decode independently of the server's fixed-width row type. A second
// cell could disclose a source identifier even when the first is correct.
func singleColumn(reply []byte, column string) ([]string, bool) {
	var table struct {
		Columns []string
		Rows    [][]string
	}
	dec := json.NewDecoder(bytes.NewReader(reply))
	dec.DisallowUnknownFields()
	if !json.Valid(reply) || dec.Decode(&table) != nil ||
		!slices.Equal(table.Columns, []string{column}) || table.Rows == nil {
		return nil, false
	}
	refs := make([]string, 0, len(table.Rows))
	for _, row := range table.Rows {
		if len(row) != 1 || row[0] == "" {
			return nil, false
		}
		refs = append(refs, row[0])
	}
	return refs, true
}

// TestFerryColumn tests the exact response a reader may see. Only the
// selected destination belongs on the ticket. Reject extra cells or fields
// that could reveal a passenger, while accepting a named empty column.
func TestFerryColumn(t *testing.T) {
	for _, body := range []string{
		`{"columns":["s"],"rows":[["F2","Jo"]]}`,
		`{"columns":["s"],"rows":[["F2"]],"source":"Jo"}`,
		`{"columns":["s"],"rows":[[]]}`,
		`{"columns":["s"],"rows":null}`,
		`{"columns":["p"],"rows":[["Jo"]]}`,
	} {
		_, ok := singleColumn([]byte(body), "s")
		require.False(t, ok)
	}
	got, ok := singleColumn([]byte(`{"columns":["s"],"rows":[]}`), "s")
	require.True(t, ok)
	require.Equal(t, []string{}, got)
}

const ferryNodes = `_:Jo <dgraph.type> "Passenger" .
_:Sam <dgraph.type> "Passenger" .
_:F1 <dgraph.type> "Sailing" .
_:F2 <dgraph.type> "Sailing" .
`

// checkFerryMatrix tests the booking examples through Alpha in both insertion orders.
// A clerk needs one ticket per matching pair, even on a shared sailing. Expect the same rows
// in either order and an access error for a reader without permission to see identifiers.
func checkFerryMatrix(t *testing.T, root *dgraphapi.HTTPClient, db api.DgraphClient,
	active *atomic.Pointer[ferrySnapshot]) {
	t.Helper()
	active.Store(nil)
	const nodes = ferryNodes
	const jo1 = "_:Jo <booked> _:F1 .\n"
	const jo2 = "_:Jo <booked> _:F2 .\n"
	const sam2 = "_:Sam <booked> _:F2 .\n"
	const extra = `_:Lee <dgraph.type> "Passenger" .
_:Port <dgraph.type> "Port" .
_:Jo <booked> _:Port .
_:Port <booked> _:F2 .
_:F2 <dgraph.type> "Afternoon" .`
	const self = `_:X <dgraph.type> "Passenger" .
_:X <dgraph.type> "Sailing" .
_:X <booked> _:X .`

	type bookings map[string][]string
	for _, tc := range []fixture.Graph{
		{Name: "empty", NQuads: nodes,
			Pairs: bookings{"Jo": nil, "Sam": nil}, Rows: nil},
		{Name: "one", NQuads: nodes + jo2,
			Pairs: bookings{"Jo": {"F2"}, "Sam": nil}, Rows: []string{"F2"}},
		{Name: "shared", NQuads: nodes + jo2 + sam2,
			Pairs: bookings{"Jo": {"F2"}, "Sam": {"F2"}}, Rows: []string{"F2", "F2"}},
		{Name: "different", NQuads: nodes + jo1 + sam2,
			Pairs: bookings{"Jo": {"F1"}, "Sam": {"F2"}}, Rows: []string{"F1", "F2"}},
		{Name: "both", NQuads: nodes + jo1 + jo2,
			Pairs: bookings{"Jo": {"F1", "F2"}, "Sam": nil}, Rows: []string{"F1", "F2"}},
		{Name: "mixed", NQuads: nodes + jo1 + jo2 + sam2 + extra,
			Pairs: bookings{"Jo": {"F1", "F2"}, "Sam": {"F2"}, "Lee": nil}, Rows: []string{"F1", "F2", "F2"}},
		{Name: "reverse only", NQuads: nodes + "_:F2 <booked> _:Jo .",
			Pairs: bookings{"Jo": nil, "Sam": nil}, Rows: nil},
		{Name: "self", NQuads: self,
			Pairs: bookings{"X": {"X"}}, Rows: []string{"X"}},
		city.Roads(), europe.Memberships(), bookstore.Calls(),
	} {
		for _, order := range []string{"original", "reversed"} {
			ok := t.Run(tc.Name+"/"+order, func(t *testing.T) {
				defer active.Store(nil)
				ns, err := root.AddNamespace()
				require.NoError(t, err)
				require.Positive(t, ns)
				admin := httpUser(t, dgraphapi.DefaultUser, dgraphapi.DefaultPassword, ns)
				desk := clerk(t, admin, ns, "desk", "dgraph.type", "booked")
				denied := []string{clerk(t, admin, ns, "no-uid", "dgraph.type", "booked")}
				if tc.Name == "empty" {
					denied = append(denied, clerk(t, admin, ns, "visitor", "dgraph.type"), clerk(t, admin, ns, "blind", "booked"))
				}
				ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
				defer cancel()
				ctx = metadata.AppendToOutgoingContext(ctx, "accessJwt", admin.AccessJwt)
				_, err = db.Alter(ctx, &api.Operation{Schema: "booked: [uid] .\nnote: string ."})
				require.NoError(t, err)
				lines := strings.Split(strings.TrimSpace(tc.NQuads), "\n")
				if order == "reversed" {
					slices.Reverse(lines)
					lines = append(lines, `_:Clock <note> "Open" .`)
				}
				data := []byte(strings.Join(lines, "\n") + "\n")
				write, err := db.Query(ctx, &api.Request{CommitNow: true, Mutations: []*api.Mutation{{SetNquads: data}}})
				require.NoError(t, err)
				names := make(map[string]string)
				for name, uid := range write.Uids {
					require.NotEmpty(t, uid)
					names[uid] = name
				}
				want := make(map[string][]string)
				for passenger, trips := range tc.Pairs {
					id := write.Uids[passenger]
					require.NotEmpty(t, id)
					want[id] = nil
					for _, trip := range trips {
						require.NotEmpty(t, write.Uids[trip])
						want[id] = append(want[id], write.Uids[trip])
					}
				}
				require.Eventually(t, func() bool {
					return worker.AclCachePtr.CanReadGQL(ns, []string{"desk-readers"}, "booked") &&
						worker.AclCachePtr.CanReadGQL(ns, []string{"no-uid-readers"}, "booked")
				}, 10*time.Second, 100*time.Millisecond)
				s, why := prepareFerry(ctx, db, ns, write.GetTxn().GetCommitTs(), want, "desk", "visitor", "blind")
				require.Empty(t, why)
				active.Store(s)
				reply := postFerry(t, desk, deskQuery, 200)
				refs, valid := singleColumn(reply, "s")
				require.True(t, valid)
				var got []string
				for _, id := range refs {
					got = append(got, names[id])
				}
				require.ElementsMatch(t, tc.Rows, got)
				for _, peer := range denied {
					problem := postFerry(t, peer, deskQuery, 403)
					require.True(t, bytes.Equal(bytes.TrimSpace(problem), []byte(`{"error":"access"}`)))
				}
			})
			if !ok {
				t.FailNow()
			}
		}
	}
}
