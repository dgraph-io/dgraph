//go:build gql_experiment

/*
 * SPDX-License-Identifier: Apache-2.0
 */

package europe

import "testing"

// TestGroupMemberships tests what a traveler can infer from shared groups.
// France and Denmark belong to the EU and Schengen. Switzerland adds a third
// Schengen membership and Andorra adds none. Expect all six links, including
// the French euro area membership.
func TestGroupMemberships(t *testing.T) {
	Memberships().CheckProjection(t, `{"passengers":[
        {"uid":"France","booked":[{"uid":"EuroArea"},{"uid":"Schengen"},{"uid":"EU"}]},
        {"uid":"Denmark","booked":[{"uid":"Schengen"},{"uid":"EU"}]},
        {"uid":"Switzerland","booked":[{"uid":"Schengen"}]},
        {"uid":"Andorra"}
    ]}`)
}
