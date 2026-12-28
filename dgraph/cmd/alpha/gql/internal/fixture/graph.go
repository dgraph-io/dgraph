//go:build gql_experiment

/*
 * SPDX-License-Identifier: Apache-2.0
 */

package fixture

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dgraph-io/dgraph/v25/dgraph/cmd/alpha/gql/internal/projection"
)

// Graph describes a small set of directed links loaded through the booking
// mapping. Pairs includes sources without a link. Rows counts every arrival.
type Graph struct {
	Name, NQuads string
	Pairs        map[string][]string
	Rows         []string
}

// CheckProjection uses readable names as IDs in the sample DQL response.
// The live test repeats the check with the IDs assigned by Alpha.
func (g Graph) CheckProjection(t *testing.T, data string) {
	t.Helper()
	manifest := make(map[string][]string, len(g.Pairs))
	for source, targets := range g.Pairs {
		manifest[source] = slices.Sorted(slices.Values(targets))
	}
	table := projection.FromDQL(t.Context(), []byte(data), "s", manifest)
	require.NotNil(t, table)
	var got []string
	for _, row := range table.Rows {
		got = append(got, row[0])
	}
	require.ElementsMatch(t, g.Rows, got)
}
