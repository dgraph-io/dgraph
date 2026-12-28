//go:build gql_experiment

/*
 * SPDX-License-Identifier: Apache-2.0
 */

package city

import "github.com/dgraph-io/dgraph/v25/dgraph/cmd/alpha/gql/internal/fixture"

// Roads maps just the direct links onto the test server's booking schema.
// Only Harbour has both an arrival at Office and a return road.
func Roads() fixture.Graph {
	return fixture.Graph{
		Name: "city",
		NQuads: `_:Museum <dgraph.type> "Passenger" .
_:Square <dgraph.type> "Passenger" .
_:Harbour <dgraph.type> "Passenger" .
_:Office <dgraph.type> "Passenger" .
_:Museum <dgraph.type> "Sailing" .
_:Square <dgraph.type> "Sailing" .
_:Harbour <dgraph.type> "Sailing" .
_:Office <dgraph.type> "Sailing" .
_:Museum <booked> _:Office .
_:Square <booked> _:Office .
_:Harbour <booked> _:Office .
_:Office <booked> _:Harbour .`,
		Pairs: map[string][]string{
			"Museum": {"Office"}, "Square": {"Office"}, "Harbour": {"Office"}, "Office": {"Harbour"},
		},
		Rows: []string{"Office", "Office", "Office", "Harbour"},
	}
}

// Questions returns the complete statements that both fixed mappings must reject.
func Questions() []string {
	return []string{firstTurn, crossingQuery, bikeRoutes, bridgeClosure}
}

// Which roads leave Home and how long do they take?
const firstTurn = `MATCH (h:Place)-[r:ROAD]->(n:Place)
WHERE h.place = 'Home'
RETURN n.place, r.minutes`

// Which rides reach the office?
const bikeRoutes = `MATCH p = ACYCLIC (h:Place)-[r:ROAD WHERE r.bike = TRUE]->{1,5}(o:Place)
WHERE h.place = 'Home' AND o.place = 'Office'
RETURN p`

// Which rides avoid crossing B?
const bridgeClosure = `MATCH p = ACYCLIC (h:Place)
  -[r:ROAD WHERE r.bike = TRUE AND
    (r.crossing IS NULL OR r.crossing <> 'B')]->{1,5}(o:Place)
WHERE h.place = 'Home' AND o.place = 'Office'
RETURN p`

// Which way can I cross C?
const crossingQuery = `MATCH (a:Place)-[r:ROAD]->(b:Place)
WHERE r.crossing = 'C'
RETURN a.place, b.place`
