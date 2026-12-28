//go:build gql_experiment

/*
 * SPDX-License-Identifier: Apache-2.0
 */

package ferry

import (
	"regexp"
	"strings"
	"testing"

	"github.com/dgraph-io/dgraph/v25/gql"
)

const ferryParserExample = "MATCH (p:Passenger)-[:BOOKED]->(s:Sailing) RETURN s"

// TestParseFerry tests the ticket clerk's choice of variable names and spacing.
// The output column must follow a renamed sailing. Both bindings and the
// projected name should retain their original positions in the statement.
func TestParseFerry(t *testing.T) {
	const renamed = "\r\n MATCH\t(Guest_1 :Passenger) - [ : BOOKED ] ->\n ( trip7 :Sailing ) RETURN trip7 "
	for _, tc := range []struct {
		input string
		want  ferryStatement
	}{
		{ferryParserExample, ferryStatement{"p", "s", 7, 32, 50}},
		{renamed, ferryStatement{"Guest_1", "trip7", 10, 51, 75}},
		{"MATCH(P:Passenger)-[:BOOKED]->(p:Sailing)RETURN p", ferryStatement{"P", "p", 6, 31, 48}},
		{"MATCH (p:Passenger)-[:BOOKED]->(RETURN:Sailing) RETURN RETURN", ferryStatement{"p", "RETURN", 7, 32, 55}},
		{ferryParserExample + strings.Repeat(" ", 4096-len(ferryParserExample)), ferryStatement{"p", "s", 7, 32, 50}},
	} {
		if got, err := parseFerry(tc.input, gql.BookingMapping()); err != nil || got != tc.want {
			t.Errorf("got %+v, %+v, want %+v", got, err, tc.want)
		}
	}
}

// TestParseFerryDiagnostics tests malformed and unsupported statements.
// A clerk needs to know what to fix before submitting another query.
// Each failure should identify the category, line and column and yield no operation.
func TestParseFerryDiagnostics(t *testing.T) {
	const match = "MATCH (p:Passenger)-[:BOOKED]->(s:Sailing)"
	for _, tc := range []struct {
		input, category string
		line, column    int
	}{
		{"", "syntax", 1, 1},
		{"match (p:Passenger)", "syntax", 1, 1},
		{"MATCH (1p:Passenger)", "syntax", 1, 8},
		{"MATCH (_p:Passenger)", "syntax", 1, 8},
		{"MATCH (π:Passenger)", "syntax", 1, 8},
		{"MATCH (p:Passenger", "syntax", 1, 19},
		{"MATCH (p:Passenger-[:BOOKED]->(s:Sailing) RETURN s", "syntax", 1, 19},
		{"MATCH (p:Passenger)-[:BOOKED]->(s:Sailing\r\n RETURN s", "syntax", 2, 2},
		{match + " return s", "syntax", 1, 44},
		{match + " RETURN\n", "syntax", 2, 1},
		{match + " RETURN trip", "unbound", 1, 51},
		{match + "\nRETURN\r\n\tS", "unbound", 3, 2},
		{"INSERT (p:Passenger)", "unsupported", 1, 1},
		{"MATCH ($p:Passenger)", "unsupported", 1, 8},
		{"MATCH (p:Guest)-[:BOOKED]->(s:Sailing) RETURN s", "unsupported", 1, 10},
		{"MATCH (p:Passenger)<-[:BOOKED]-(s:Sailing) RETURN s", "unsupported", 1, 20},
		{"MATCH (p:Passenger)-[:BOOKED*]->(s:Sailing) RETURN s", "unsupported", 1, 29},
		{"MATCH (p:Passenger)-[:BOOKED]->(p:Sailing) RETURN p", "unsupported", 1, 33},
		{match + "-[:BOOKED]->(p:Passenger) RETURN s", "unsupported", 1, 43},
		{match + " WHERE p.id = 3 RETURN s", "unsupported", 1, 44},
		{match + " DELETE p", "unsupported", 1, 44},
		{match + " RETURN p", "unsupported", 1, 51},
		{match + " RETURN COUNT(s)", "unsupported", 1, 51},
		{match + " RETURN DISTINCT s", "unsupported", 1, 51},
		{ferryParserExample + ".name", "unsupported", 1, 52},
		{ferryParserExample + "; " + ferryParserExample, "unsupported", 1, 52},
		{ferryParserExample + " ORDER BY s", "unsupported", 1, 53},
		{ferryParserExample + "\x00", "unsupported", 1, 52},
	} {
		got, err := parseFerry(tc.input, gql.BookingMapping())
		want := ferryError{tc.category, tc.line, tc.column}
		if got != (ferryStatement{}) || err == nil || *err != want {
			t.Errorf("%q gave %+v, %+v, want no statement and %+v", tc.input, got, err, want)
		}
	}
}

// FuzzParseFerry tests arbitrary inputs up to the statement limit, including deep nesting.
// A typo must never crash the desk or start a different operation. Only a complete
// match returning the bound sailing should pass the independent grammar check.
func FuzzParseFerry(f *testing.F) {
	for _, s := range []string{
		ferryParserExample, "", "MATCH (\xff", "DELETE s",
		"MATCH " + strings.Repeat("(", 2045) + strings.Repeat(")", 2045),
		"MATCH (p:Passenger)-[:BOOKED]->(s:Sailing) RETURN p",
	} {
		f.Add(s)
	}

	// Check acceptance against the whole shape independently of the token
	// scanner and its diagnostics. RETURN and the next name need a separator.
	const name = `([A-Za-z][A-Za-z0-9_]*)`
	const space = `[ \t\r\n]`
	shape := regexp.MustCompile(strings.Join([]string{
		"^", "MATCH", `\(`, name, ":", "Passenger", `\)`, "-", `\[`, ":", "BOOKED", `\]`,
		"->", `\(`, name, ":", "Sailing", `\)`, "RETURN" + space + "+" + name, "$",
	}, space+"*"))
	f.Fuzz(func(t *testing.T, input string) {
		if len(input) > 4096 {
			t.Skip()
		}
		stmt, err := parseFerry(input, gql.BookingMapping())
		m := shape.FindStringSubmatch(input)
		accept := m != nil && m[1] != m[2] && m[2] == m[3]
		if accept {
			if err != nil || stmt.source != m[1] || stmt.target != m[2] {
				t.Fatalf("unexpected statement %+v, error %+v", stmt, err)
			}
		} else if err == nil || err.Line < 1 || err.Column < 1 || stmt != (ferryStatement{}) {
			t.Fatalf("expected a diagnostic, got %+v, %+v", stmt, err)
		}
	})
}
