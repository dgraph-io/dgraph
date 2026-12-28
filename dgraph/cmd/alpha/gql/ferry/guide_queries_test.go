//go:build gql_experiment

/*
 * SPDX-License-Identifier: Apache-2.0
 */

package ferry

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dgraph-io/dgraph/v25/dgraph/cmd/alpha/gql/bookstore"
	"github.com/dgraph-io/dgraph/v25/dgraph/cmd/alpha/gql/city"
	"github.com/dgraph-io/dgraph/v25/dgraph/cmd/alpha/gql/europe"
)

func guideStatements() []string {
	return slices.Concat(bookstore.Guide().Questions(), city.Guide().Questions(), europe.Guide().Questions())
}

// TestFerryGuideStatements tests the inputs shared by both walkthroughs.
// A repeated or oversized query could hide a missing example or fail before
// parsing. Each of the fifteen questions must be distinct and fit one request.
func TestFerryGuideStatements(t *testing.T) {
	queries := guideStatements()
	require.Len(t, queries, 15)
	seen := make(map[string]bool)
	for _, query := range queries {
		require.NotEmpty(t, query)
		require.LessOrEqual(t, len(query), ferryBytes)
		require.False(t, seen[query], "duplicate guide question: %s", query)
		seen[query] = true
	}
}
