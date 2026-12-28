//go:build gql_experiment

/*
 * SPDX-License-Identifier: Apache-2.0
 */

package guide

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
)

var ErrLimit = errors.New("guide traversal limit exceeded")

type evaluation struct {
	ctx       context.Context
	graph     *Graph
	remaining int
	err       error
}

// Bound failed probes as well as successful rows. A search can do a lot of
// work before it finds even one route to the office.
func (e *evaluation) visit() bool {
	if e.err == nil {
		e.err = e.ctx.Err()
		e.remaining--
		if e.err == nil && e.remaining < 0 {
			e.err = ErrLimit
		}
	}
	return e.err == nil
}

func (n node) bind(b binding, v *element) bool {
	if n.label != v.label || n.field != "" && v.properties[n.field] != n.value {
		return false
	}
	if n.name != "" {
		if prev, exists := b[n.name]; exists {
			return prev == v
		}
		b[n.name] = v
	}
	return true
}

type walk struct {
	*evaluation
	pattern
	rows []binding
}

func (w *walk) extend(b binding, path []*element, minutes, index, depth int) {
	if !w.visit() {
		return
	}
	if index == len(w.steps) {
		if len(w.rows) >= 1000 {
			w.err = ErrLimit
			return
		}
		if w.path != "" {
			stops := make([]string, len(path))
			for i, v := range path {
				stops[i] = v.properties[w.graph.model.Nodes[v.label]].(string)
			}
			b[w.path] = &element{properties: map[string]any{"": Path{Stops: stops, Minutes: minutes}}}
		}
		w.rows = append(w.rows, b)
		return
	}
	s := w.steps[index]
	for _, l := range path[len(path)-1].links {
		if !w.visit() {
			return
		}
		if l.reverse != s.reverse || l.edge.label != s.label {
			continue
		}
		if w.path != "" && slices.Contains(path, l.next) {
			continue
		}
		next := maps.Clone(b)
		if s.name != "" {
			next[s.name] = l.edge
		}
		if s.filter != nil && !s.filter(next) {
			continue
		}
		if s.repeated {
			delete(next, s.name)
		}
		duration, _ := l.edge.properties["minutes"].(float64)
		total := minutes + int(duration)
		trail := append(path, l.next)
		// A quantifier applies to the relationship. Only the last stop
		// binds the destination variable, even on a five-road ride.
		if depth+1 < s.limit {
			w.extend(b, trail, total, index, depth+1)
		}
		if s.end.bind(next, l.next) {
			w.extend(next, trail, total, index+1, 0)
		}
	}
}

func (e *evaluation) match(m pattern, input []binding, optional bool) []binding {
	w := walk{evaluation: e, pattern: m}
	for _, b := range input {
		before := len(w.rows)
		for _, n := range e.graph.nodes {
			if !e.visit() {
				return nil
			}
			row := maps.Clone(b)
			if m.start.bind(row, n) {
				w.extend(row, []*element{n}, 0, 0, 0)
			}
		}
		if optional && len(w.rows) == before {
			// A missing shop leaves its country visible, with null shop fields.
			row := maps.Clone(b)
			markMissing := func(n node) {
				if _, bound := row[n.name]; n.name != "" && !bound {
					row[n.name] = nil
				}
			}
			markMissing(m.start)
			for _, s := range m.steps {
				markMissing(s.end)
			}
			w.rows = append(w.rows, row)
		}
		if len(w.rows) > 1000 {
			e.err = ErrLimit
			return nil
		}
	}
	return w.rows
}

// Run evaluates the statement locally. No token from the statement goes
// into the DQL selection or a network request.
func (g *Graph) Run(ctx context.Context, input string) (Table, error) {
	q, err := g.model.parse(input)
	if err != nil {
		return Table{}, err
	}
	e := evaluation{ctx: ctx, graph: g, remaining: 100000}
	rows := []binding{{}}
	for _, m := range q.matches {
		rows = e.match(m, rows, false)
	}
	rows = e.filter(q, rows)
	for _, m := range q.optional {
		rows = e.match(m, rows, true)
	}
	if e.err != nil {
		return Table{}, e.err
	}
	if err = ctx.Err(); err != nil {
		return Table{}, err
	}
	return q.project(rows), nil
}

func (e *evaluation) filter(q query, rows []binding) []binding {
	return slices.DeleteFunc(rows, func(b binding) bool {
		if q.where != nil && !q.where(b) {
			return true
		}
		return q.exclude != nil && len(e.match(*q.exclude, []binding{b}, false)) != 0
	})
}

func (q query) project(rows []binding) Table {
	var t Table
	for _, c := range q.columns {
		t.Columns = append(t.Columns, c.name)
	}
	if q.aggregate {
		counts := make([]any, len(q.columns))
		for i, c := range q.columns {
			n := 0
			for _, b := range rows {
				if b[c.variable] != nil && (c.when == nil || c.when(b)) {
					n++
				}
			}
			counts[i] = n
		}
		t.Rows = [][]any{counts}
		return t
	}
	seen := make(map[string]bool)
	for _, b := range rows {
		row := make([]any, len(q.columns))
		for i, c := range q.columns {
			if v := b[c.variable]; v != nil {
				row[i] = v.properties[c.property]
			}
		}
		if q.distinct {
			key, _ := json.Marshal(row)
			if seen[string(key)] {
				continue
			}
			seen[string(key)] = true
		}
		t.Rows = append(t.Rows, row)
	}
	if q.order >= 0 {
		slices.SortStableFunc(t.Rows, func(a, b []any) int {
			left, _ := a[q.order].(string)
			right, _ := b[q.order].(string)
			return cmp.Compare(left, right)
		})
	}
	return t
}
