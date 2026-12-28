//go:build gql_experiment

/*
 * SPDX-License-Identifier: Apache-2.0
 */

package bookstore

import (
	"testing"

	"github.com/dgraph-io/dgraph/v25/systest/gql/internal/mutation"
)

// TestBookstoreMutation tests a caller with two outgoing calls.
// A developer needs both branches of the offer calculation. Keeping
// just the first callee must fail the direct-call check.
func TestBookstoreMutation(t *testing.T) {
	mutation.Check(t, "../../../dgraph/cmd/alpha/gql/bookstore",
		"../internal/projection/projection.go", "TestDirectCalls",
		"for _, id := range targets {", "for _, id := range targets[:min(1, len(targets))] {")
}

// TestDuplicateCallersMutation tests keeping repeated paths after DISTINCT.
// The duplicate warning for a single caller must fail the coverage check.
func TestDuplicateCallersMutation(t *testing.T) {
	mutation.Check(t, "../../../dgraph/cmd/alpha/gql/bookstore", "../internal/guide/run.go",
		"TestCallerCoverage", "if q.distinct {", "if q.distinct && false {")
}

// TestRecordedCoverageMutation tests ignoring the test inventory.
// A warning for an already covered caller must fail the check.
func TestRecordedCoverageMutation(t *testing.T) {
	mutation.Check(t, "../../../dgraph/cmd/alpha/gql/bookstore", "../internal/guide/run.go",
		"TestCallerCoverage", "q.exclude != nil", "false && q.exclude != nil")
}
