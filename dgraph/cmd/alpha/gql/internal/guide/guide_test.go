//go:build gql_experiment

/*
 * SPDX-License-Identifier: Apache-2.0
 */

package guide

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

var roads = Model{Nodes: map[string]string{"Place": "place"}, Edges: map[string]string{"ROAD": "road"}}

// TestGuideInputs tests name binding and malformed statements. A rider
// can rename a stop variable but a misspelled field or unbounded walk
// must give an error instead of a misleading empty route list.
func TestGuideInputs(t *testing.T) {
	graph, err := roads.Decode([]byte(`{"Place":[{"uid":"1","place":"Pier"}]}`))
	require.NoError(t, err)
	const valid = "MATCH (stop:Place) RETURN stop.place AS destination"
	got, err := graph.Run(t.Context(), valid)
	require.NoError(t, err)
	require.Equal(t, Table{Columns: []string{"destination"}, Rows: [][]any{{"Pier"}}}, got)
	for _, q := range []string{"", valid + " DELETE stop", strings.Repeat(" ", 4097),
		"MATCH (s:Place) RETURN x.place",
		"MATCH (s:Place) RETURN s.places",
		"MATCH (s:Place)-[:ROAD]->{1,6}(d:Place) RETURN d.place",
		"MATCH (s:Place)-[:ROAD]->{1,}(d:Place) RETURN d.place",
		"MATCH (s:Place)-[:ROAD]->(s:Place) RETURN s.place",
		"MATCH (s:Place)-[:OTHER]->(d:Place) RETURN d.place",
		"MATCH (s:Place) WHERE s.place = 'Pier RETURN s.place",
		"MATCH (s:Place) WHERE s.place = 'Pier' NOT EXISTS { MATCH (s) } RETURN s.place",
		"MATCH (s:Place) WHERE NOT EXISTS { MATCH (x:Place) } RETURN x.place",
	} {
		_, err = graph.Run(t.Context(), q)
		require.Error(t, err, q)
	}
}

// TestGuideBounds tests cancellation and expansion limits on a loop.
// A cyclist should get a clear error without a partial list when a
// canceled search or too many route combinations prevent completion.
func TestGuideBounds(t *testing.T) {
	graph, err := roads.Decode([]byte(`{"Place":[{"uid":"1","place":"Pier","road":[{"uid":"1"}]}]}`))
	require.NoError(t, err)
	const q = "MATCH (a:Place)-[:ROAD]->{1,5}(b:Place) RETURN b.place"
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = graph.Run(ctx, q)
	require.ErrorIs(t, err, context.Canceled)
	// The first walk produces too many rows. The second never finds
	// its destination and must stop on the work budget alone.
	for _, target := range []string{"(b:Place)", "(b:Place {place: 'Absent'})"} {
		query := "MATCH (a:Place)" + strings.Repeat("-[:ROAD]->{1,5}(:Place)", 7) + "-[:ROAD]->" + target + " RETURN b.place"
		got, err := graph.Run(t.Context(), query)
		require.ErrorIs(t, err, ErrLimit)
		require.Empty(t, got.Rows)
	}
}

// TestGuideInventory tests incomplete records. If the destination of a
// road is missing, a cyclist needs an error before any route is offered.
func TestGuideInventory(t *testing.T) {
	for _, data := range []string{`{}`, `{"Place":[{"uid":"1"}]}`,
		`{"Place":[{"uid":"1","place":"Pier","road":[{"uid":"2"}]}]}`} {
		_, err := roads.Decode([]byte(data))
		require.Error(t, err)
	}
}

// TestGuideBindings tests the scope of a repeated road name. A rider
// reusing the name for the destination should see the pier, even when
// the last road is also called r inside the pattern.
func TestGuideBindings(t *testing.T) {
	graph, err := roads.Decode([]byte(`{"Place":[{"uid":"1","place":"Pier","road":[{"uid":"1"}]}]}`))
	require.NoError(t, err)
	result, err := graph.Run(t.Context(), "MATCH (a:Place)-[r:ROAD]->{1,2}(r:Place) RETURN r.place")
	require.NoError(t, err)
	require.Equal(t, [][]any{{"Pier"}, {"Pier"}}, result.Rows)
}
