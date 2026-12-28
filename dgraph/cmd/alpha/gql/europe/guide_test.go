//go:build gql_experiment

/*
 * SPDX-License-Identifier: Apache-2.0
 */

package europe

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestCurrencyCounts tests shared currency links and missing optional matches.
// A traveler needs separate domestic, membership and shop counts. Two
// domestic users yield 2, 1, 0, 1 and a missing currency yields four zeros.
func TestCurrencyCounts(t *testing.T) {
	graph, err := Guide().Model.Decode([]byte(`{
 "Area":[{"uid":"1","area":"Euro area"},{"uid":"2","area":"Schengen"}],
 "Currency":[{"uid":"3","code":"EUR"},{"uid":"4","code":"CHF"}],
 "Country":[
 {"uid":"5","country":"A","member":[{"uid":"1"}],"currency":{"uid":"3"}},
 {"uid":"6","country":"B","member":[{"uid":"2"}],"currency":{"uid":"3"}},
 {"uid":"7","country":"C","member":[{"uid":"2"}],"currency":{"uid":"4"},"someShops":[{"uid":"3"}]}]
 }`))
	require.NoError(t, err)
	for code, want := range map[string][]any{"EUR": {2, 1, 0, 1}, "CHF": {1, 0, 0, 0}, "GBP": {0, 0, 0, 0}} {
		q := strings.Replace(euroCounts, "'EUR'", "'"+code+"'", 1)
		got, err := graph.Run(t.Context(), q)
		require.NoError(t, err)
		require.Equal(t, [][]any{want}, got.Rows, code)
	}
}
