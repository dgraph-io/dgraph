//go:build gql_experiment

/*
 * SPDX-License-Identifier: Apache-2.0
 */

package bookstore

import "github.com/dgraph-io/dgraph/v25/dgraph/cmd/alpha/gql/internal/fixture"

// Calls maps just the direct links onto the test server's booking schema.
// Two paths reach the discount, but only one direct call enters it.
func Calls() fixture.Graph {
	return fixture.Graph{
		Name: "bookstore",
		NQuads: `_:previewOffer <dgraph.type> "Passenger" .
_:priceWithCoupon <dgraph.type> "Passenger" .
_:renewalOffer <dgraph.type> "Passenger" .
_:applyCoupon <dgraph.type> "Passenger" .
_:priceWithCoupon <dgraph.type> "Sailing" .
_:renewalOffer <dgraph.type> "Sailing" .
_:applyCoupon <dgraph.type> "Sailing" .
_:calculateDiscount <dgraph.type> "Sailing" .
_:previewOffer <booked> _:priceWithCoupon .
_:previewOffer <booked> _:renewalOffer .
_:priceWithCoupon <booked> _:applyCoupon .
_:renewalOffer <booked> _:applyCoupon .
_:applyCoupon <booked> _:calculateDiscount .`,
		Pairs: map[string][]string{
			"previewOffer": {"priceWithCoupon", "renewalOffer"}, "priceWithCoupon": {"applyCoupon"},
			"renewalOffer": {"applyCoupon"}, "applyCoupon": {"calculateDiscount"},
		},
		Rows: []string{"priceWithCoupon", "renewalOffer", "applyCoupon", "applyCoupon", "calculateDiscount"},
	}
}

// Questions returns the complete statements that both fixed mappings must reject.
func Questions() []string {
	return []string{directCallers, discountPaths, cycleQuery, untestedCallers, changeQuery}
}

// Who calls the old discount function?
const directCallers = `MATCH (f:CodeUnit)-[:CALLS]->(d:CodeUnit)
WHERE d.fn = 'calculateDiscount'
RETURN f.fn`

// Which routes reach the discount function?
const discountPaths = `MATCH p = ACYCLIC (e:HttpRoute)-[:ENTRY]->(h:CodeUnit)
                   -[:CALLS]->{1,3}(d:CodeUnit)
WHERE d.fn = 'calculateDiscount'
RETURN e.endpoint, p`

// Which function calls us back?
const cycleQuery = `MATCH (f:CodeUnit)-[:CALLS]->(g:CodeUnit)-[:CALLS]->(f)
WHERE f.fn = 'relatedTitles'
RETURN g.fn`

// Which callers lack a recorded test?
const untestedCallers = `MATCH (f:CodeUnit)-[:CALLS]->{1,3}(d:CodeUnit)
WHERE d.fn = 'calculateDiscount'
  AND NOT EXISTS { MATCH (t:TestCase)-[:COVERS]->(f) }
RETURN DISTINCT f.fn`

// Which commit changed both functions?
const changeQuery = `MATCH (oldFn:CodeUnit)<-[:CHANGED]-(c:ChangeSet)-[:CHANGED]->(newFn:CodeUnit)
WHERE oldFn.fn = 'calculateDiscount' AND newFn.fn = 'quotePrice'
RETURN c.revision`
