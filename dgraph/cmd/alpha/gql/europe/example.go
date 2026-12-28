//go:build gql_experiment

/*
 * SPDX-License-Identifier: Apache-2.0
 */

package europe

import "github.com/dgraph-io/dgraph/v25/dgraph/cmd/alpha/gql/internal/fixture"

// Memberships maps just the direct links onto the test server's booking schema.
// Andorra is in none of the three groups. Switzerland is in Schengen alone.
func Memberships() fixture.Graph {
	return fixture.Graph{
		Name: "europe",
		NQuads: `_:France <dgraph.type> "Passenger" .
_:Denmark <dgraph.type> "Passenger" .
_:Switzerland <dgraph.type> "Passenger" .
_:Andorra <dgraph.type> "Passenger" .
_:EU <dgraph.type> "Sailing" .
_:Schengen <dgraph.type> "Sailing" .
_:EuroArea <dgraph.type> "Sailing" .
_:France <booked> _:EU .
_:France <booked> _:Schengen .
_:France <booked> _:EuroArea .
_:Denmark <booked> _:EU .
_:Denmark <booked> _:Schengen .
_:Switzerland <booked> _:Schengen .`,
		Pairs: map[string][]string{
			"France": {"EU", "Schengen", "EuroArea"}, "Denmark": {"EU", "Schengen"},
			"Switzerland": {"Schengen"}, "Andorra": nil,
		},
		Rows: []string{"EU", "EU", "Schengen", "Schengen", "Schengen", "EuroArea"},
	}
}

// Questions returns the complete statements that both fixed mappings must reject.
func Questions() []string {
	return []string{cashQuery, outsideQuery, shopQuery, basisQuery, clueQuery, euroCounts}
}

// Where should I bring other cash?
const cashQuery = `MATCH (:Area {area: 'EU'})<-[:IN_AREA]-(c:Country)-[:IN_AREA]->(:Area {area: 'Schengen'}),
      (c)-[:USES]->(m:Currency)
WHERE m.code <> 'EUR'
RETURN c.country, m.code
ORDER BY c.country`

// Where can I use euros in the EU outside Schengen?
const outsideQuery = `MATCH (:Area {area: 'EU'})<-[:IN_AREA]-(c:Country)-[:USES]->(:Currency {code: 'EUR'})
WHERE NOT EXISTS { MATCH (c)-[:IN_AREA]->(:Area {area: 'Schengen'}) }
RETURN c.country
ORDER BY c.country`

// Can I pay in euros and what change will I get?
const shopQuery = `MATCH (:Area {area: 'Schengen'})<-[:IN_AREA]-(c:Country)-[:USES]->(m:Currency)
WHERE NOT EXISTS { MATCH (c)-[:IN_AREA]->(:Area {area: 'EU'}) }
OPTIONAL MATCH (c)-[s:SHOPS_ACCEPT]->(accepted:Currency)
RETURN c.country, m.code AS domesticCode, accepted.code AS acceptedCode, s.change
ORDER BY c.country`

// Why is the euro used outside the euro area?
const basisQuery = `MATCH (c:Country)-[u:USES]->(m:Currency {code: 'EUR'})
WHERE NOT EXISTS { MATCH (c)-[:IN_AREA]->(:Area {area: 'Euro area'}) }
RETURN c.country, m.code, u.basis
ORDER BY c.country`

// Which countries fit both clues?
const clueQuery = `MATCH (:Country {country: 'Switzerland'})-[:IN_AREA]->(a:Area {area: 'Schengen'})<-[:IN_AREA]-(c:Country),
      (:Country {country: 'Andorra'})-[:USES]->(m:Currency)<-[:USES]-(c)
RETURN c.country
ORDER BY c.country`

// How many countries use euros in each way?
const euroCounts = `MATCH (c:Country), (eur:Currency {code: 'EUR'})
OPTIONAL MATCH (c)-[d:USES]->(eur)
OPTIONAL MATCH (c)-[z:IN_AREA]->(:Area {area: 'Euro area'})
OPTIONAL MATCH (c)-[s:IN_AREA]->(:Area {area: 'Schengen'})
OPTIONAL MATCH (c)-[shop:SHOPS_ACCEPT]->(eur)
RETURN COUNT(d) AS domestic,
       COUNT(CASE WHEN z IS NOT NULL THEN d END) AS inEuroArea,
       COUNT(CASE WHEN z IS NOT NULL AND s IS NOT NULL THEN d END) AS inBoth,
       COUNT(shop) AS inShops`
