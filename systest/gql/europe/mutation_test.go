//go:build gql_experiment

/*
 * SPDX-License-Identifier: Apache-2.0
 */

package europe

import (
	"testing"

	"github.com/dgraph-io/dgraph/v25/systest/gql/internal/mutation"
)

// TestEuropeMutation tests whether two countries can share a group.
// A traveler needs each membership. Removing adjacent repeats must
// lose a Schengen entry and fail the six-link check.
func TestEuropeMutation(t *testing.T) {
	mutation.Check(t, "../../../dgraph/cmd/alpha/gql/europe",
		"../internal/projection/projection.go", "TestGroupMemberships",
		"return table\n}", "table.Rows = slices.Compact(table.Rows)\n return table\n}")
}

// TestConditionalCountMutation tests ignoring the condition on a count.
// A country outside the euro area must spoil the expected totals.
func TestConditionalCountMutation(t *testing.T) {
	mutation.Check(t, "../../../dgraph/cmd/alpha/gql/europe", "../internal/guide/run.go",
		"TestCurrencyCounts", "c.when(b)", "c.when(b) || true")
}

// TestOptionalMatchMutation tests dropping countries with no shop link.
// The traveler must see domestic users even without shop data. Losing them must fail the count check.
func TestOptionalMatchMutation(t *testing.T) {
	mutation.Check(t, "../../../dgraph/cmd/alpha/gql/europe", "../internal/guide/run.go",
		"TestCurrencyCounts", "optional && len(w.rows) == before", "optional && len(w.rows) == before && false")
}
