//go:build gql_experiment

/*
 * SPDX-License-Identifier: Apache-2.0
 */

// Package guide evaluates a small set of GQL constructs in a test client.
// The client only sees the result of a fixed, authenticated DQL read.
package guide

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Model describes the labels and properties of one trusted fixture.
// A node has one identifying string. An edge can carry Dgraph facets.
type Model struct {
	Nodes  map[string]string   // label -> identifying predicate
	Edges  map[string]string   // label -> predicate
	Facets map[string][]string // edge label -> selected facet keys
}

type element struct {
	label      string
	properties map[string]any
	links      []link
}

type link struct {
	edge, next *element
	reverse    bool
}

type Graph struct {
	model Model
	nodes []*element
}

// Decode joins the selected records by UID. A missing target must fail the
// whole read. Dropping a road or a test silently could change the answer.
func (m Model) Decode(data []byte) (*Graph, error) {
	var blocks map[string][]map[string]any
	if err := json.Unmarshal(data, &blocks); err != nil {
		return nil, err
	}
	g := &Graph{model: m}
	byID := make(map[string]*element)
	for label, field := range m.Nodes {
		rows, ok := blocks[label]
		if !ok {
			return nil, fmt.Errorf("missing block %s", label)
		}
		for _, row := range rows {
			id, _ := row["uid"].(string)
			name, _ := row[field].(string)
			if id == "" || name == "" || byID[id] != nil {
				return nil, fmt.Errorf("invalid %s record", label)
			}
			n := &element{label: label, properties: map[string]any{field: name}}
			byID[id] = n
			g.nodes = append(g.nodes, n)
		}
	}
	for label := range m.Nodes {
		for _, row := range blocks[label] {
			source := byID[row["uid"].(string)]
			for kind, pred := range m.Edges {
				raw, present := row[pred]
				if !present {
					continue
				}
				targets, list := raw.([]any)
				if !list {
					targets = []any{raw}
				} // entry and currency are singular.
				for _, target := range targets {
					obj, _ := target.(map[string]any)
					id, _ := obj["uid"].(string)
					dest := byID[id]
					if dest == nil {
						return nil, errors.New("missing link target")
					}
					e := &element{label: kind, properties: map[string]any{}}
					for _, key := range m.Facets[kind] {
						if v, ok := obj[pred+"|"+key]; ok {
							switch v.(type) {
							case string, bool, float64:
								e.properties[key] = v
							default:
								return nil, errors.New("invalid facet")
							}
						}
					}
					source.links = append(source.links, link{edge: e, next: dest})
					dest.links = append(dest.links, link{edge: e, next: source, reverse: true})
				}
			}
		}
	}
	return g, nil
}

// Fixture keeps the setup and the fixed selection separate from query text.
type Fixture struct {
	Name, Schema, RDF, Selection string
	Fields                       []string
	Model                        Model
	Examples                     []Example
}

// Questions returns every complete statement for the fixed mapping rejection checks.
func (f Fixture) Questions() []string {
	var queries []string
	for _, ex := range f.Examples {
		queries = append(queries, ex.Query)
	}
	return queries
}

func (f Fixture) NQuads() (string, error) {
	_, data, ok := strings.Cut(f.RDF, "set {")
	if !ok {
		return "", errors.New("expected an RDF set block")
	}
	data, _, ok = strings.Cut(data, "}")
	if !ok {
		return "", errors.New("unterminated set block")
	}
	return data, nil
}

type Example struct {
	Name, Query string
	Want        Table
	Ordered     bool
}

type Table struct {
	Columns []string
	Rows    [][]any
}

// Path displays the stops in order and the sum of road times for a ride.
type Path struct {
	Stops   []string
	Minutes int `json:",omitempty"`
}
