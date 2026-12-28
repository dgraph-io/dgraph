//go:build gql_experiment

/*
 * SPDX-License-Identifier: Apache-2.0
 */

package guide

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
)

type query struct {
	matches, optional   []pattern
	where               predicate
	exclude             *pattern
	columns             []column
	distinct, aggregate bool
	order               int
}

type pattern struct {
	path  string
	start node
	steps []step
}

type node struct{ name, label, field, value string }

type step struct {
	name, label       string
	reverse, repeated bool
	filter            predicate
	limit             int
	end               node
}

type column struct {
	name, variable, property string
	when                     predicate
}

type binding map[string]*element
type predicate func(binding) bool

// Keep keywords case-sensitive and consume the entire input, including
// punctuation outside the exercise grammar.
var token = regexp.MustCompile(`[a-zA-Z_][a-zA-Z_0-9]*|[0-9]+|'[^'\r\n]*'|->|<-|<>|\S`)
var identifier = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z_0-9]*$`)

type parser struct {
	model  Model
	tokens []string
	names  map[string]string
	err    error
}

func (p *parser) peek() string {
	if len(p.tokens) == 0 {
		return ""
	}
	return p.tokens[0]
}

func (p *parser) accept(s string) bool {
	if p.err != nil || len(p.tokens) == 0 || p.peek() != s {
		return false
	}
	p.tokens = p.tokens[1:]
	return true
}

func (p *parser) need(s string) {
	if !p.accept(s) && p.err == nil {
		p.err = fmt.Errorf("expected %s before %q", s, p.peek())
	}
}

func (p *parser) name() string {
	s := p.peek()
	if !identifier.MatchString(s) {
		p.err = errors.New("expected a name")
		return ""
	}
	p.need(s)
	return s
}

func (p *parser) literal() string {
	s := p.peek()
	if len(s) < 2 || s[0] != '\'' {
		p.err = errors.New("expected a quoted value")
		return ""
	}
	p.need(s)
	return s[1 : len(s)-1]
}

func (p *parser) declare(name, label string) {
	if name == "" {
		return
	}
	if p.names[name] != "" {
		p.err = fmt.Errorf("duplicate binding %s", name)
	}
	p.names[name] = label
}

func (p *parser) node() node {
	p.need("(")
	var n node
	if p.peek() != ":" {
		n.name = p.name()
	}
	if p.accept(":") {
		n.label = p.name()
		if p.model.Nodes[n.label] == "" {
			p.err = fmt.Errorf("unknown node label %s", n.label)
		}
		p.declare(n.name, n.label)
	} else {
		n.label = p.names[n.name]
		if p.model.Nodes[n.label] == "" {
			p.err = errors.New("expected an existing node binding")
		}
	}
	if p.accept("{") {
		n.field = p.name()
		if p.model.Nodes[n.label] != n.field {
			p.err = errors.New("unknown node property")
		}
		p.need(":")
		n.value = p.literal()
		p.need("}")
	}
	p.need(")")
	return n
}

func (p *parser) pattern() pattern {
	var m pattern
	if p.peek() != "(" {
		m.path = p.name()
		p.declare(m.path, "path")
		p.need("=")
		p.need("ACYCLIC")
	}
	m.start = p.node()
	for p.err == nil && (p.peek() == "-" || p.peek() == "<-") {
		s := step{limit: 1, reverse: p.accept("<-")}
		if !s.reverse {
			p.need("-")
		}
		p.need("[")
		if p.peek() != ":" {
			s.name = p.name()
		}
		p.need(":")
		s.label = p.name()
		if p.model.Edges[s.label] == "" {
			p.err = fmt.Errorf("unknown edge label %s", s.label)
		}
		p.declare(s.name, s.label)
		if p.accept("WHERE") {
			s.filter = p.conditions(false)
		}
		p.need("]")
		if s.reverse {
			p.need("-")
		} else {
			p.need("->")
		}
		if p.accept("{") {
			p.need("1")
			p.need(",")
			bound := p.peek()
			limit, err := strconv.Atoi(bound)
			if err != nil || limit < 1 || limit > 5 {
				p.err = errors.New("expected a hop bound from 1 to 5")
			} else {
				p.need(bound)
			}
			s.limit = limit
			s.repeated = true
			// A repeated edge is only visible inside its per-hop filter.
			delete(p.names, s.name)
			p.need("}")
		}
		s.end = p.node()
		m.steps = append(m.steps, s)
	}
	return m
}

func (p *parser) property(variable string) string {
	p.need(".")
	key := p.name()
	label := p.names[variable]
	if p.model.Nodes[label] != key && !slices.Contains(p.model.Facets[label], key) {
		p.err = fmt.Errorf("unknown property %s.%s", variable, key)
	}
	return key
}

func (p *parser) condition() predicate {
	if p.accept("(") {
		left := p.condition()
		p.need("OR")
		right := p.condition()
		p.need(")")
		return func(b binding) bool { return left(b) || right(b) }
	}
	v := p.name()
	if p.names[v] == "" {
		p.err = fmt.Errorf("unknown binding %s", v)
	}
	key := ""
	if p.peek() == "." {
		key = p.property(v)
	}
	if p.accept("IS") {
		negated := p.accept("NOT")
		p.need("NULL")
		return func(b binding) bool { return (b[v] == nil || key != "" && b[v].properties[key] == nil) != negated }
	}
	if key == "" {
		p.err = errors.New("expected a property comparison")
	}
	unequal := p.accept("<>")
	if !unequal {
		p.need("=")
	}
	var want any
	switch {
	case p.accept("TRUE"):
		want = true
	case p.accept("FALSE"):
		want = false
	default:
		want = p.literal()
	}
	return func(b binding) bool {
		if b[v] == nil {
			return false
		}
		got := b[v].properties[key]
		return got != nil && (got == want) != unequal
	}
}

// The examples use conjunctions, with one parenthesized alternative for
// unmarked roads. NOT EXISTS is a correlated pattern with its own scope.
func (p *parser) conditions(allowExclude bool) predicate {
	var tests []predicate
	for !allowExclude || p.peek() != "NOT" {
		tests = append(tests, p.condition())
		if !p.accept("AND") {
			if p.peek() == "NOT" {
				p.err = errors.New("expected AND before NOT EXISTS")
			}
			break
		}
	}
	return func(b binding) bool {
		for _, test := range tests {
			if !test(b) {
				return false
			}
		}
		return true
	}
}

func (p *parser) column(aggregate bool) column {
	var c column
	if aggregate {
		p.need("COUNT")
		p.need("(")
		if p.accept("CASE") {
			p.need("WHEN")
			c.when = p.conditions(false)
			p.need("THEN")
		}
		c.variable = p.name()
		if c.when != nil {
			p.need("END")
		}
		p.need(")")
		p.need("AS")
		c.name = p.name()
	} else {
		c.variable = p.name()
		c.name = c.variable
		if p.names[c.variable] != "path" {
			c.property = p.property(c.variable)
			c.name += "." + c.property
		}
		if p.accept("AS") {
			c.name = p.name()
		}
	}
	if p.names[c.variable] == "" {
		p.err = fmt.Errorf("unknown return binding %s", c.variable)
	}
	return c
}

func (m Model) parse(input string) (query, error) {
	q := query{order: -1}
	if len(input) > 4096 {
		return q, errors.New("statement too long")
	}
	p := parser{model: m, tokens: token.FindAllString(input, -1), names: make(map[string]string)}
	p.need("MATCH")
	for {
		q.matches = append(q.matches, p.pattern())
		if !p.accept(",") {
			break
		}
	}
	if p.accept("WHERE") {
		q.where = p.conditions(true)
		if p.accept("NOT") {
			p.need("EXISTS")
			p.need("{")
			p.need("MATCH")
			outer := maps.Clone(p.names)
			inner := p.pattern()
			q.exclude = &inner
			p.names = outer
			p.need("}")
		}
	}
	for p.accept("OPTIONAL") {
		p.need("MATCH")
		q.optional = append(q.optional, p.pattern())
	}
	p.need("RETURN")
	q.distinct = p.accept("DISTINCT")
	q.aggregate = p.peek() == "COUNT"
	for {
		q.columns = append(q.columns, p.column(q.aggregate))
		if !p.accept(",") {
			break
		}
	}
	if p.accept("ORDER") {
		p.need("BY")
		key := p.name()
		key += "." + p.property(key)
		for i, c := range q.columns {
			if c.name == key && m.Nodes[p.names[c.variable]] == c.property {
				q.order = i
			}
		}
		if q.order < 0 {
			p.err = errors.New("expected a returned name to sort by")
		}
	}
	if p.err != nil {
		return q, p.err
	}
	if len(p.tokens) > 0 {
		return q, fmt.Errorf("unexpected token %q", p.peek())
	}
	return q, nil
}
