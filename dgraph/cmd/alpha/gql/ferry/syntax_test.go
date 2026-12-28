//go:build gql_experiment

/*
 * SPDX-License-Identifier: Apache-2.0
 */

package ferry

import (
	"strings"

	"github.com/dgraph-io/dgraph/v25/gql"
)

type ferryStatement struct {
	source, target string
	// Byte offsets of the two bindings and the use of the target after RETURN.
	sourceAt, targetAt, returnAt int
}

type ferryError struct {
	Category string `json:"error"`
	Line     int    `json:"line,omitempty"`
	Column   int    `json:"column,omitempty"`
}

func ferryLetter(c byte) bool {
	return 'A' <= c && c <= 'Z' || 'a' <= c && c <= 'z'
}

// The caller has skipped whitespace. Consume a whole name so that e.g.
// RETURNtrip cannot be read as two tokens. The arrow is a single token.
func ferryToken(s string) string {
	if len(s) == 0 {
		return ""
	}
	if strings.HasPrefix(s, "->") {
		return "->"
	}
	n := 1
	if ferryLetter(s[0]) {
		for n < len(s) && (ferryLetter(s[n]) || '0' <= s[n] && s[n] <= '9' || s[n] == '_') {
			n++
		}
	}
	return s[:n]
}

// parseFerry checks the one directed match after the HTTP size check. Only the
// projected name leaves the parser for use in the response. The storage
// predicates and query are fixed independently of these names.
func parseFerry(input string, m gql.Mapping) (ferryStatement, *ferryError) {
	var stmt ferryStatement
	var pos int
	fail := func(category string) (ferryStatement, *ferryError) {
		// The accepted prefix is ASCII. Count a CRLF pair as one line break.
		prefix := strings.ReplaceAll(input[:pos], "\r\n", "\n")
		prefix = strings.ReplaceAll(prefix, "\r", "\n")
		return ferryStatement{}, &ferryError{
			Category: category,
			Line:     1 + strings.Count(prefix, "\n"),
			Column:   len(prefix) - strings.LastIndexByte(prefix, '\n'),
		}
	}

	if m.Selection() == "" {
		return fail("unsupported")
	}
	rest := input
	for _, want := range [...]string{
		"MATCH", "(", "<source>", ":", m.Source, ")",
		"-", "[", ":", m.Relationship, "]", "->",
		"(", "<target>", ":", m.Target, ")", "RETURN", "<result>", "", // End of input.
	} {
		rest = strings.TrimLeft(rest, " \t\r\n")
		pos = len(input) - len(rest)
		got := ferryToken(rest)
		rest = rest[len(got):]
		if got == want {
			continue
		}
		if got == "" {
			return fail("syntax")
		}
		if want == "" || strings.Contains("$*.<{;", got) {
			return fail("unsupported")
		}
		if !ferryLetter(got[0]) {
			if want == "->" && got == "-" || want == "RETURN" && got == "-" {
				return fail("unsupported")
			}
			return fail("syntax")
		}
		switch want {
		case "<source>":
			stmt.source, stmt.sourceAt = got, pos
		case "<target>":
			if got == stmt.source {
				return fail("unsupported")
			}
			stmt.target, stmt.targetAt = got, pos
		case "<result>":
			tail := strings.TrimLeft(rest, " \t\r\n")
			if got == stmt.source || got == "DISTINCT" && tail != "" || strings.HasPrefix(tail, "(") {
				return fail("unsupported")
			}
			if got != stmt.target {
				return fail("unbound")
			}
			stmt.returnAt = pos
		case "MATCH", "RETURN":
			if strings.EqualFold(got, want) {
				return fail("syntax")
			}
			return fail("unsupported")
		case m.Source, m.Relationship, m.Target:
			return fail("unsupported")
		default:
			return fail("syntax")
		}
	}
	return stmt, nil
}
