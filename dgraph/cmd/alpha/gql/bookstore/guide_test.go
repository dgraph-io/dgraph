//go:build gql_experiment

/*
 * SPDX-License-Identifier: Apache-2.0
 */

package bookstore

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestCallerCoverage tests a diamond of calls with one recorded test.
// A maintainer needs one warning for the shared caller even though two
// paths reach the changed function. The covered branch should be absent.
func TestCallerCoverage(t *testing.T) {
	graph, err := Guide().Model.Decode([]byte(`{
 "HttpRoute":[],"ChangeSet":[],
 "TestCase":[{"uid":"5","testName":"TestLeft","covers":[{"uid":"2"}]}],
 "CodeUnit":[
 {"uid":"1","fn":"shared","calls":[{"uid":"2"},{"uid":"3"}]},
 {"uid":"2","fn":"left","calls":[{"uid":"4"}]},
 {"uid":"3","fn":"right","calls":[{"uid":"4"}]},
 {"uid":"4","fn":"price"}]
 }`))
	require.NoError(t, err)
	q := strings.Replace(untestedCallers, "calculateDiscount", "price", 1)
	got, err := graph.Run(t.Context(), q)
	require.NoError(t, err)
	require.ElementsMatch(t, [][]any{{"shared"}, {"right"}}, got.Rows)
	all, err := graph.Run(t.Context(), strings.Replace(q, "DISTINCT ", "", 1))
	require.NoError(t, err)
	require.ElementsMatch(t, [][]any{{"shared"}, {"shared"}, {"right"}}, all.Rows)
}
