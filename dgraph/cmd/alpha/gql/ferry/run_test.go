//go:build gql_experiment

/*
 * SPDX-License-Identifier: Apache-2.0
 */

package ferry

import (
	"os"
	"testing"
)

// TestFerryDemo tests ticket printing through Alpha's real HTTP server.
// The clerk needs one row per booking, even for a shared sailing. A reader
// without permission must get an access error, including on an empty ferry.
func TestFerryDemo(t *testing.T) {
	runFerryCluster(t, func(stop, start func()) func() {
		other := runFerryChecks(t, stop, start)
		return func() { checkFerryAudit(t, other) }
	})
}

// TestFerryWalkthrough tests the answer and refusals for one fixed mapping.
// A contributor should see three tickets or two street references, a clear
// access error for a visitor and no way to switch the graph by query.
func TestFerryWalkthrough(t *testing.T) {
	runFerryCluster(t, func(_, _ func()) func() {
		return runFerryWalkthrough(t, os.Getenv("DGRAPH_GQL_EXAMPLE"))
	})
}
