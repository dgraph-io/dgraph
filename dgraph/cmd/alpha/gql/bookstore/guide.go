//go:build gql_experiment

/*
 * SPDX-License-Identifier: Apache-2.0
 */

package bookstore

import (
	_ "embed"

	"github.com/dgraph-io/dgraph/v25/dgraph/cmd/alpha/gql/internal/guide"
)

//go:embed testdata/schema.dql
var schema string

//go:embed testdata/codebase.rdf
var rdf string

// Guide pairs each statement with an independently worked answer on the full graph.
func Guide() guide.Fixture {
	return guide.Fixture{
		Name: "bookstore", Schema: schema, RDF: rdf,
		Fields: []string{"fn", "endpoint", "testName", "revision", "calls", "entry", "covers", "changed"},
		Selection: `{
  CodeUnit(func: has(fn)) { uid fn calls { uid } }
  HttpRoute(func: has(endpoint)) { uid endpoint entry { uid } }
  TestCase(func: has(testName)) { uid testName covers { uid } }
  ChangeSet(func: has(revision)) { uid revision changed { uid } }
}`,
		Model: guide.Model{
			Nodes: map[string]string{"CodeUnit": "fn", "HttpRoute": "endpoint", "TestCase": "testName", "ChangeSet": "revision"},
			Edges: map[string]string{"CALLS": "calls", "ENTRY": "entry", "COVERS": "covers", "CHANGED": "changed"},
		},
		Examples: []guide.Example{
			{Name: "directCallers", Query: directCallers, Want: guide.Table{
				Columns: []string{"f.fn"},
				Rows:    [][]any{{"applyCoupon"}, {"monthlyRevenue"}},
			}},
			{Name: "discountPaths", Query: discountPaths, Want: guide.Table{
				Columns: []string{"e.endpoint", "p"},
				Rows: [][]any{{"POST /offers", guide.Path{Stops: []string{"POST /offers", "previewOffer", "priceWithCoupon", "applyCoupon", "calculateDiscount"}}},
					{"POST /offers", guide.Path{Stops: []string{"POST /offers", "previewOffer", "renewalOffer", "applyCoupon", "calculateDiscount"}}},
					{"GET /reports", guide.Path{Stops: []string{"GET /reports", "salesReport", "monthlyRevenue", "calculateDiscount"}}}},
			}},
			{Name: "cycleQuery", Query: cycleQuery, Want: guide.Table{
				Columns: []string{"g.fn"},
				Rows:    [][]any{{"relatedAuthors"}},
			}},
			{Name: "untestedCallers", Query: untestedCallers, Want: guide.Table{
				Columns: []string{"f.fn"},
				Rows:    [][]any{{"monthlyRevenue"}, {"renewalOffer"}},
			}},
			{Name: "changeQuery", Query: changeQuery, Want: guide.Table{
				Columns: []string{"c.revision"},
				Rows:    [][]any{{"c08"}},
			}},
		},
	}
}
