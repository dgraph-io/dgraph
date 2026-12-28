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
