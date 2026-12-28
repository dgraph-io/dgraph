//go:build gql_experiment

/*
 * SPDX-License-Identifier: Apache-2.0
 */

package city

import (
	_ "embed"

	"github.com/dgraph-io/dgraph/v25/dgraph/cmd/alpha/gql/internal/guide"
)

//go:embed testdata/schema.dql
var schema string

//go:embed testdata/city.rdf
var rdf string

// Guide pairs each statement with an independently worked answer on the full graph.
func Guide() guide.Fixture {
	ride := func(minutes int, stops ...string) guide.Path { return guide.Path{Stops: stops, Minutes: minutes} }
	return guide.Fixture{
		Name: "city", Schema: schema, RDF: rdf,
		Fields: []string{"place", "road"},
		Selection: `{
  Place(func: has(place)) {
    uid place
    road @facets(minutes,bike,crossing) { uid }
  }
}`,
		Model: guide.Model{
			Nodes:  map[string]string{"Place": "place"},
			Edges:  map[string]string{"ROAD": "road"},
			Facets: map[string][]string{"ROAD": {"minutes", "bike", "crossing"}},
		},
		Examples: []guide.Example{
			{Name: "firstTurn", Query: firstTurn, Want: guide.Table{
				Columns: []string{"n.place", "r.minutes"},
				Rows:    [][]any{{"Park", 1.0}, {"School", 3.0}, {"Station", 2.0}},
			}},
			{Name: "crossingQuery", Query: crossingQuery, Want: guide.Table{
				Columns: []string{"a.place", "b.place"},
				Rows:    [][]any{{"Library", "Hospital"}, {"Hospital", "Library"}},
			}},
			{Name: "bikeRoutes", Query: bikeRoutes, Want: guide.Table{
				Columns: []string{"p"},
				Rows: [][]any{{ride(6, "Home", "Park", "Market", "Square", "Office")},
					{ride(8, "Home", "Park", "Cafe", "Market", "Square", "Office")},
					{ride(8, "Home", "Station", "Museum", "Office")},
					{ride(11, "Home", "School", "Library", "Hospital", "Harbour", "Office")}},
			}},
			{Name: "bridgeClosure", Query: bridgeClosure, Want: guide.Table{
				Columns: []string{"p"},
				Rows: [][]any{{ride(8, "Home", "Station", "Museum", "Office")},
					{ride(11, "Home", "School", "Library", "Hospital", "Harbour", "Office")}},
			}},
		},
	}
}
