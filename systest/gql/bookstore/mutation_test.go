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
