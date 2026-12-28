//go:build gql_experiment

/*
 * SPDX-License-Identifier: Apache-2.0
 */

package city

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dgraph-io/dgraph/v25/dgraph/cmd/alpha/gql/internal/guide"
)

// TestBridgeDetour tests every hop against bike access and a changed closure.
// A rider can take an unmarked approach but must never take a forbidden
// shortcut or revisit Home. Only the six-minute ride over B should remain.
func TestBridgeDetour(t *testing.T) {
	graph, err := Guide().Model.Decode([]byte(`{"Place":[
 {"uid":"1","place":"Home","road":[
 {"uid":"2","road|bike":true,"road|minutes":2},
 {"uid":"3","road|bike":false,"road|minutes":1},
 {"uid":"4","road|bike":true,"road|minutes":1,"road|crossing":"A"}]},
 {"uid":"2","place":"Hill","road":[
 {"uid":"1","road|bike":true,"road|minutes":2},
 {"uid":"3","road|bike":true,"road|minutes":4,"road|crossing":"B"}]},
 {"uid":"3","place":"Office"},
 {"uid":"4","place":"Pier","road":[{"uid":"3","road|bike":true,"road|minutes":1}]}
 ]}`))
	require.NoError(t, err)
	q := strings.Replace(bridgeClosure, "'B'", "'A'", 1)
	got, err := graph.Run(t.Context(), q)
	require.NoError(t, err)
	require.Equal(t, [][]any{{guide.Path{Stops: []string{"Home", "Hill", "Office"}, Minutes: 6}}}, got.Rows)
	short, err := graph.Run(t.Context(), strings.Replace(q, "{1,5}", "{1,1}", 1))
	require.NoError(t, err)
	require.Empty(t, short.Rows)
}
