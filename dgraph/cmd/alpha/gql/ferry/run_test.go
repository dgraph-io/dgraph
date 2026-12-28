//go:build gql_experiment

/*
 * SPDX-License-Identifier: Apache-2.0
 */

package ferry

import "testing"

// TestFerryDemo tests ticket printing through Alpha's real HTTP server.
// The clerk needs one row per booking, even for a shared sailing. A reader
// without permission must get an access error, including on an empty ferry.
func TestFerryDemo(t *testing.T) {
	runFerryCluster(t, func(stop, start func()) func() {
		other := runFerryChecks(t, stop, start)
		return func() { checkFerryAudit(t, other) }
	})
}
