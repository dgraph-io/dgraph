//go:build gql_experiment

/*
 * SPDX-License-Identifier: Apache-2.0
 */

package ferry

import (
	"testing"

	"github.com/dgraph-io/dgraph/v25/systest/gql/internal/mutation"
)

// TestFerryMutations tests how the desk handles invalid requests and results.
// A reader should see their own tickets and no extra identifiers. Expect each
// weakened check to fail its named test after a passing baseline.
func TestFerryMutations(t *testing.T) {
	const dir = "../../../dgraph/cmd/alpha/gql/ferry"
	for _, tc := range []struct{ name, file, test, before, after string }{
		{"ignore the final fixture commit", "setup_test.go", "TestFerrySetupCancellation",
			"WaitForTs(ctx, commit)", "WaitForTs(ctx, 0)"},
		{"count bookings in the street inventory", "setup_test.go", "TestFerryMappings",
			"m.Predicate, m.Predicate, m.Selection()", `"booked", m.Predicate, m.Selection()`},
		{"unbound return", "syntax_test.go", "TestParseFerryDiagnostics",
			"got != stmt.target", "false"},
		{"wrong passenger", "../internal/projection/projection.go", "TestFerryProjection",
			"!slices.Equal(targets, want)", "false"},
		{"assume the default tenant", "observe_test.go", "TestFerryAttribution",
			"e.Namespace != nil &&", ""},
		{"ignore an extra identifier", "matrix_test.go", "TestFerryColumn",
			"len(row) != 1", "len(row) < 1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mutation.Check(t, dir, tc.file, tc.test, tc.before, tc.after)
		})
	}
}
