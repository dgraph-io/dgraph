//go:build gql_experiment

/*
 * SPDX-License-Identifier: Apache-2.0
 */

package ferry

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestFerryProjection tests the link between each passenger and their sailing.
// Swapping Jo's and Sam's tickets leaves the total unchanged but sends both to
// the wrong ferry. Reject that swap and keep both tickets on a shared sailing.
func TestFerryProjection(t *testing.T) {
	manifest := map[string][]string{"0x1": {"0x41"}, "0x2": {"0x42"}}
	s := ferrySnapshot{manifest: manifest}
	project := func(data string) *ferryTable {
		return s.project(t.Context(), []byte(data), ferryStatement{target: "trip"})
	}
	const shared = `{"passengers":[{"uid":"0x1","booked":[{"uid":"0x42"}]},{"uid":"0x2","booked":[{"uid":"0x42"}]}]}`
	require.Nil(t, project(
		`{"passengers":[{"uid":"0x1","booked":[{"uid":"0x42"}]},{"uid":"0x2","booked":[{"uid":"0x41"}]}]}`))
	manifest["0x1"] = []string{"0x42"}
	want := &ferryTable{Columns: []string{"trip"}, Rows: [][1]string{{"0x42"}, {"0x42"}}}
	require.Equal(t, want, project(shared))
	require.Nil(t, project(`{"passengers":[{"uid":"0x1","booked":[{"uid":"0x42"}]},{"uid":"0x2"}]}`))
	require.Nil(t, project(
		`{"passengers":[{"uid":"0x1","booked":[{"uid":"0x42"}]},{"uid":"0x1","booked":[{"uid":"0x42"}]}]}`))
	require.Nil(t, project(`{"passengers":[],"unexpected":true}`))
	require.Nil(t, project(shared+"{}"))
	require.Nil(t, project("{}"))
}
