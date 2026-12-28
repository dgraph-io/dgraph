//go:build gql_experiment

/*
 * SPDX-License-Identifier: Apache-2.0
 */

package gql

import (
	"testing"

	"github.com/dgraph-io/dgraph/v25/systest/gql/internal/mutation"
)

// TestGQLMutations tests the tenant, timestamp and grant checks on worker tasks.
// A stale or unauthorized read could expose the wrong bookings. Each change
// must break its named test after an unchanged run passes.
func TestGQLMutations(t *testing.T) {
	for _, tc := range []struct{ name, dir, file, test, before, after string }{
		{"allow a stale snapshot", "../../gql", "task.go", "TestReadScope",
			"q.ReadTs == r.ts", "true"},
		{"accept another local predicate", "../../gql", "task.go", "TestReadScope",
			"q.Attr == x.NamespaceAttr(r.ns, r.link)", "true"},
		{"read streets on a booking grant", "../../worker", "gql.go", "TestFerryReadPolicy",
			"granted(predicate)", `granted("booked")`},
		{"either grant", "../../worker", "gql.go", "TestFerryReadPolicy",
			`granted(gql.TypePredicate) && granted(predicate)`, `granted(gql.TypePredicate) || granted(predicate)`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mutation.Check(t, tc.dir, tc.file, tc.test, tc.before, tc.after)
		})
	}
}

// TestGuideBudgetMutation tests removing the traversal budget.
// A rider should never have to wait for every possible detour to be
// ruled out. An unchecked search must fail the time-independent limit test.
func TestGuideBudgetMutation(t *testing.T) {
	mutation.Check(t, "../../dgraph/cmd/alpha/gql/internal/guide", "run.go",
		"TestGuideBounds", "e.remaining < 0", "false")
}
