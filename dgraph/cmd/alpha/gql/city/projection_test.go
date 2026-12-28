//go:build gql_experiment

/*
 * SPDX-License-Identifier: Apache-2.0
 */

package city

import "testing"

// TestOfficeRoads tests which end of each road reaches the rider's map.
// Three roads lead to Office and one returns to Harbour. Expect Office three
// times and Harbour once, even though all four places have outgoing links.
func TestOfficeRoads(t *testing.T) {
	Roads().CheckProjection(t, `{"passengers":[
        {"uid":"Museum","booked":[{"uid":"Office"}]},
        {"uid":"Square","booked":[{"uid":"Office"}]},
        {"uid":"Harbour","booked":[{"uid":"Office"}]},
        {"uid":"Office","booked":[{"uid":"Harbour"}]}
    ]}`)
}
