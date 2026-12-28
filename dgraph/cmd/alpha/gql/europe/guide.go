//go:build gql_experiment

/*
 * SPDX-License-Identifier: Apache-2.0
 */

package europe

import (
	_ "embed"

	"github.com/dgraph-io/dgraph/v25/dgraph/cmd/alpha/gql/internal/guide"
)

//go:embed testdata/schema.dql
var schema string

//go:embed testdata/countries.rdf
var rdf string

// Guide pairs each statement with an independently worked answer on the full graph.
func Guide() guide.Fixture {
	return guide.Fixture{
		Name: "europe", Schema: schema, RDF: rdf,
		Fields: []string{"area", "country", "code", "member", "currency", "someShops"},
		Selection: `{
  Area(func: has(area)) { uid area }
  Currency(func: has(code)) { uid code }
  Country(func: has(country)) {
    uid country
    member { uid }
    currency @facets(basis) { uid }
    someShops @facets(change) { uid }
  }
}`,
		Model: guide.Model{
			Nodes:  map[string]string{"Area": "area", "Country": "country", "Currency": "code"},
			Edges:  map[string]string{"IN_AREA": "member", "USES": "currency", "SHOPS_ACCEPT": "someShops"},
			Facets: map[string][]string{"USES": {"basis"}, "SHOPS_ACCEPT": {"change"}},
		},
		Examples: []guide.Example{
			{Name: "cashQuery", Query: cashQuery, Ordered: true, Want: guide.Table{
				Columns: []string{"c.country", "m.code"},
				Rows:    [][]any{{"Denmark", "DKK"}, {"Poland", "PLN"}},
			}},
			{Name: "outsideQuery", Query: outsideQuery, Ordered: true, Want: guide.Table{
				Columns: []string{"c.country"},
				Rows:    [][]any{{"Ireland"}},
			}},
			{Name: "shopQuery", Query: shopQuery, Ordered: true, Want: guide.Table{
				Columns: []string{"c.country", "domesticCode", "acceptedCode", "s.change"},
				Rows:    [][]any{{"Norway", "NOK", nil, nil}, {"Switzerland", "CHF", "EUR", "CHF"}},
			}},
			{Name: "basisQuery", Query: basisQuery, Ordered: true, Want: guide.Table{
				Columns: []string{"c.country", "m.code", "u.basis"},
				Rows:    [][]any{{"Andorra", "EUR", "Monetary agreement"}, {"Montenegro", "EUR", "De facto use"}},
			}},
			{Name: "clueQuery", Query: clueQuery, Ordered: true, Want: guide.Table{
				Columns: []string{"c.country"},
				Rows:    [][]any{{"France"}, {"Germany"}},
			}},
			{Name: "euroCounts", Query: euroCounts, Want: guide.Table{
				Columns: []string{"domestic", "inEuroArea", "inBoth", "inShops"},
				Rows:    [][]any{{5, 3, 2, 1}},
			}},
		},
	}
}
