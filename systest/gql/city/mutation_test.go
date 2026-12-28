//go:build gql_experiment

/*
 * SPDX-License-Identifier: Apache-2.0
 */

package city

import (
	"testing"

	"github.com/dgraph-io/dgraph/v25/systest/gql/internal/mutation"
)

// TestCityMutation tests a reversal of the road direction.
// A cyclist wants the arrival point. Returning the starting place
// must fail the check for three arrivals at Office.
func TestCityMutation(t *testing.T) {
	mutation.Check(t, "../../../dgraph/cmd/alpha/gql/city",
		"../internal/projection/projection.go", "TestOfficeRoads",
		"for _, id := range targets {", "for range targets {\n id := p.UID")
}

// TestBridgeAccessMutation tests an ignored road filter.
// A forbidden shortcut must change the ride and fail the route check.
func TestBridgeAccessMutation(t *testing.T) {
	mutation.Check(t, "../../../dgraph/cmd/alpha/gql/city", "../internal/guide/run.go",
		"TestBridgeDetour", "s.filter != nil", "false && s.filter != nil")
}

// TestRepeatedStopsMutation tests allowing repeated stops.
// A detour back to Home must fail the one-route expectation.
func TestRepeatedStopsMutation(t *testing.T) {
	mutation.Check(t, "../../../dgraph/cmd/alpha/gql/city", "../internal/guide/run.go",
		"TestBridgeDetour", "slices.Contains(path, l.next)", "slices.Contains(path, l.next) && false")
}
