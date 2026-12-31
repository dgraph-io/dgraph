/*
 * SPDX-FileCopyrightText: © 2017-2026 Istari Digital, Inc.
 * SPDX-License-Identifier: Apache-2.0
 */

package x

import (
	"bytes"
	"encoding/json"
	"flag"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/pkg/errors"
	"github.com/stretchr/testify/require"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

var updateAbortReasons = flag.Bool("update-abort-reasons", false,
	"rewrite abort_reasons.json from abort_reason.go instead of comparing against it")

const abortReasonsFileName = "abort_reasons.json"

// abortReasonsFile is the layout of abort_reasons.json: everything about abort reasons that the
// server and the clients have to agree on. Every array holds objects, never bare strings, so that
// encoding/json's indented output is already what the repository's JSON formatter produces and the
// file can be compared byte for byte.
type abortReasonsFile struct {
	Comment    string           `json:"comment"`
	Domain     string           `json:"domain"`
	Unknown    abortReasonRow   `json:"unknown"`
	Categories []abortReasonRow `json:"categories"`
}

func renderAbortReasonsFile(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	require.NoError(t, enc.Encode(abortReasonsFile{
		Comment: "Generated from x/abort_reason.go by `go generate ./x`. Do not edit. Client " +
			"libraries share these strings and should test their own copies against this file.",
		Domain:     AbortErrorInfoDomain,
		Unknown:    abortReasonUnknownRow,
		Categories: abortReasonTable,
	}))
	return buf.Bytes()
}

// TestAbortReasonsFile keeps abort_reasons.json identical to what abort_reason.go generates. The
// clients compare their own strings against that file, so a category added or changed here without
// regenerating it would leave them checking against a stale table.
func TestAbortReasonsFile(t *testing.T) {
	want := renderAbortReasonsFile(t)
	if *updateAbortReasons {
		require.NoError(t, os.WriteFile(abortReasonsFileName, want, 0o644))
		return
	}
	got, err := os.ReadFile(abortReasonsFileName)
	require.NoError(t, err)
	require.Equal(t, string(want), string(got),
		"%s is out of date; run `go generate ./x` and commit the result", abortReasonsFileName)
}

// TestAbortReasonTableIsComplete reads the constants out of abort_reason.go and checks that every
// AbortReason* constant has exactly one row in the table, so a category cannot be declared without
// also reaching the parser, the metric label, the error detail and abort_reasons.json.
func TestAbortReasonTableIsComplete(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "abort_reason.go", nil, 0)
	require.NoError(t, err)

	var declared []string
	for _, decl := range file.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.CONST {
			continue
		}
		for _, spec := range gen.Specs {
			vs := spec.(*ast.ValueSpec)
			for i, name := range vs.Names {
				if !strings.HasPrefix(name.Name, "AbortReason") {
					continue
				}
				require.Less(t, i, len(vs.Values), "%s must be given its value directly", name.Name)
				lit, ok := vs.Values[i].(*ast.BasicLit)
				require.True(t, ok, "%s must be a string literal", name.Name)
				value, err := strconv.Unquote(lit.Value)
				require.NoError(t, err)
				declared = append(declared, value)
			}
		}
	}

	inTable := []string{abortReasonUnknownRow.Category}
	for _, row := range abortReasonTable {
		require.NotEmpty(t, row.Meaning, "category %q needs a meaning", row.Category)
		require.NotEqual(t, AbortReasonUnknown, row.Category,
			"unknown is the absence of a category, so it must not be a row Zero can report")
		require.Equal(t, row.Category, ParseAbortReason(row.Category+": detail"))
		inTable = append(inTable, row.Category)
	}
	require.ElementsMatch(t, declared, inTable,
		"every AbortReason* constant needs exactly one row in abortReasonTable")
}

func TestParseAbortReason(t *testing.T) {
	// These strings are a contract with the clients and with anyone charting txn_aborts_total by
	// reason or reading the error detail, so pin them.
	require.Equal(t, "conflict", AbortReasonConflict)
	require.Equal(t, "stale-startts", AbortReasonStaleStartTs)
	require.Equal(t, "predicate-move", AbortReasonPredicateMove)
	require.Equal(t, "unknown", AbortReasonUnknown)
	require.Equal(t, "dgraph.io", AbortErrorInfoDomain)

	const legacy = "Transaction has been aborted. Please retry"
	for _, tc := range []struct {
		name string
		msg  string
		want string
	}{
		{"conflict", "conflict: " + legacy + ". Another transaction committed to one of the same keys",
			AbortReasonConflict},
		{"stale start timestamp", "stale-startts: " + legacy + ". Its start timestamp is older",
			AbortReasonStaleStartTs},
		{"predicate move, detail has its own colon",
			"predicate-move: " + legacy + ". Mutation done in group: 1. Predicate name assigned to 2",
			AbortReasonPredicateMove},
		{"category alone", "conflict", AbortReasonConflict},
		{"case and whitespace are ignored, as in the clients", " Conflict : " + legacy,
			AbortReasonConflict},

		{"no category: a server without abort reasons", legacy, AbortReasonUnknown},
		{"no category: a cause the server declined to categorize",
			legacy + ". Tablet for name is nil", AbortReasonUnknown},
		{"no category, and the detail has a colon",
			legacy + ". unable to parse group id from x-name: strconv.ParseUint: invalid syntax",
			AbortReasonUnknown},
		{"a category this build does not know", "predicate-unavailable: " + legacy,
			AbortReasonUnknown},
		{"the placeholder itself is not a category the server sends", "unknown: " + legacy,
			AbortReasonUnknown},
		{"a category that is not at the start", legacy + ". conflict: late", AbortReasonUnknown},
		{"empty message", "", AbortReasonUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, ParseAbortReason(tc.msg))
		})
	}
}

// TestWithAbortErrorInfo checks which statuses get the ErrorInfo detail, that it names the category
// the message starts with, and that attaching it leaves the code and the message alone.
func TestWithAbortErrorInfo(t *testing.T) {
	const legacy = "Transaction has been aborted. Please retry"

	for _, row := range abortReasonTable {
		t.Run(row.Category, func(t *testing.T) {
			st := status.New(codes.Aborted, row.Category+": "+legacy+". Mutation done in group: 1")
			got := WithAbortErrorInfo(st)

			require.Equal(t, codes.Aborted, got.Code())
			require.Equal(t, st.Message(), got.Message(), "the message must not change")
			require.Len(t, got.Details(), 1)
			info := AbortErrorInfo(got.Err())
			require.NotNil(t, info)
			require.Equal(t, row.Category, info.GetReason())
			require.Equal(t, AbortErrorInfoDomain, info.GetDomain())
			require.Empty(t, info.GetMetadata())

			// Attaching twice must not add a second detail.
			again := WithAbortErrorInfo(got)
			require.Same(t, got, again)
			require.Len(t, again.Details(), 1)
		})
	}

	// A status that gets no detail is returned as the same value, so callers can tell by comparing.
	for name, st := range map[string]*status.Status{
		"an abort the Zero declined to categorize": status.New(codes.Aborted,
			legacy+". Tablet for name is nil"),
		"an abort from a Zero without abort reasons": status.New(codes.Aborted, legacy),
		"a category this build does not know": status.New(codes.Aborted,
			"predicate-unavailable: "+legacy),
		"a failure that is not an abort": status.New(codes.Unavailable, "conflict: not an abort"),
	} {
		t.Run(name, func(t *testing.T) {
			got := WithAbortErrorInfo(st)
			require.Same(t, st, got)
			require.Empty(t, got.Details())
			require.Nil(t, AbortErrorInfo(got.Err()))
		})
	}

	conflict := WithAbortErrorInfo(status.New(codes.Aborted, "conflict: "+legacy)).Err()

	t.Run("the detail is found through wrapping", func(t *testing.T) {
		wrapped := errors.Wrapf(conflict, "Failed to create guardian and groot")
		info := AbortErrorInfo(wrapped)
		require.NotNil(t, info)
		require.Equal(t, AbortReasonConflict, info.GetReason())
	})

	t.Run("errors that carry no abort detail", func(t *testing.T) {
		require.Nil(t, AbortErrorInfo(nil))
		require.Nil(t, AbortErrorInfo(errors.New("conflict: not a status")))
	})

	t.Run("a detail from another domain is not ours", func(t *testing.T) {
		foreign, err := status.New(codes.Aborted, "conflict: "+legacy).WithDetails(
			&errdetails.ErrorInfo{Reason: "RATE_LIMITED", Domain: "example.com"})
		require.NoError(t, err)
		require.Nil(t, AbortErrorInfo(foreign.Err()))

		got := WithAbortErrorInfo(foreign)
		require.Len(t, got.Details(), 2)
		require.Equal(t, AbortReasonConflict, AbortErrorInfo(got.Err()).GetReason())
	})
}

// TestAbortStatus checks the status Zero sends: the category as an ErrorInfo detail when the abort
// has one, taken from the argument and not from the message, and nothing for an abort without one.
func TestAbortStatus(t *testing.T) {
	const legacy = "Transaction has been aborted. Please retry"

	for _, row := range abortReasonTable {
		t.Run(row.Category, func(t *testing.T) {
			msg := row.Category + ": " + legacy + ". detail"
			st := AbortStatus(row.Category, msg)
			require.Equal(t, codes.Aborted, st.Code())
			require.Equal(t, msg, st.Message())
			info := AbortErrorInfo(st.Err())
			require.NotNil(t, info)
			require.Equal(t, row.Category, info.GetReason())
			require.Equal(t, AbortErrorInfoDomain, info.GetDomain())
			require.Equal(t, row.Category, AbortCategory(st))
			// The Alpha passes this status on as it is.
			require.Same(t, st, WithAbortErrorInfo(st))
		})
	}

	t.Run("the category does not depend on the wording of the message", func(t *testing.T) {
		// A later Zero may reword the message or drop its prefix. The detail still names the
		// category, and that is what the Alpha counts and passes on.
		st := AbortStatus(AbortReasonConflict, "The transaction lost a race and was aborted")
		require.Equal(t, AbortReasonUnknown, ParseAbortReason(st.Message()))
		require.Equal(t, AbortReasonConflict, AbortCategory(st))
		require.Equal(t, AbortReasonConflict, AbortErrorInfo(st.Err()).GetReason())
		require.Same(t, st, WithAbortErrorInfo(st))
	})

	for name, category := range map[string]string{
		"no category":                         "",
		"the placeholder is not a category":   AbortReasonUnknown,
		"a category that is not in the table": "predicate-unavailable",
	} {
		t.Run(name, func(t *testing.T) {
			st := AbortStatus(category, legacy+". Tablet for name is nil")
			require.Equal(t, codes.Aborted, st.Code())
			require.Empty(t, st.Details(), "an abort without a category carries no detail")
			require.Equal(t, AbortReasonUnknown, AbortCategory(st))
		})
	}
}

// TestAbortCategory checks how the Alpha reads the category of an abort it received from Zero.
func TestAbortCategory(t *testing.T) {
	const legacy = "Transaction has been aborted. Please retry"

	t.Run("a Zero from before the detail: the prefix on the message", func(t *testing.T) {
		st := status.New(codes.Aborted, "predicate-move: "+legacy)
		require.Empty(t, st.Details())
		require.Equal(t, AbortReasonPredicateMove, AbortCategory(st))
	})

	t.Run("the detail wins over the message", func(t *testing.T) {
		st, err := status.New(codes.Aborted, "conflict: "+legacy).WithDetails(
			&errdetails.ErrorInfo{Reason: AbortReasonStaleStartTs, Domain: AbortErrorInfoDomain})
		require.NoError(t, err)
		require.Equal(t, AbortReasonStaleStartTs, AbortCategory(st))
	})

	t.Run("a category newer than this build is counted as unknown", func(t *testing.T) {
		// The value of the metric label stays within the table. The detail itself is passed on to
		// the client unchanged, which may know the category.
		st, err := status.New(codes.Aborted, "internal: "+legacy).WithDetails(
			&errdetails.ErrorInfo{Reason: "internal", Domain: AbortErrorInfoDomain})
		require.NoError(t, err)
		require.Equal(t, AbortReasonUnknown, AbortCategory(st))
		passed := WithAbortErrorInfo(st)
		require.Same(t, st, passed)
		require.Equal(t, "internal", AbortErrorInfo(passed.Err()).GetReason())
	})

	t.Run("no detail and no prefix", func(t *testing.T) {
		require.Equal(t, AbortReasonUnknown, AbortCategory(status.New(codes.Aborted, legacy)))
	})
}

// TestSetStatusFromError checks what the HTTP error writers put in the response: the message
// exactly as before, and the abort category in extensions only when the error carries one.
func TestSetStatusFromError(t *testing.T) {
	const legacy = "Transaction has been aborted. Please retry"
	conflict := WithAbortErrorInfo(status.New(codes.Aborted, "conflict: "+legacy)).Err()
	uncategorized := status.Error(codes.Aborted, legacy+". Tablet for name is nil")
	plain := errors.New("startTs parameter is mandatory while trying to commit")

	type response struct {
		Errors []struct {
			Message    string                 `json:"message"`
			Extensions map[string]interface{} `json:"extensions"`
		} `json:"errors"`
		Data json.RawMessage `json:"data"`
	}
	write := func(t *testing.T, fn func(http.ResponseWriter)) (response, string) {
		t.Helper()
		rec := httptest.NewRecorder()
		fn(rec)
		var got response
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
		require.Len(t, got.Errors, 1)
		return got, rec.Body.String()
	}

	for name, writer := range map[string]func(http.ResponseWriter, string, error){
		"SetStatusFromError":         SetStatusFromError,
		"SetStatusWithDataFromError": SetStatusWithDataFromError,
	} {
		t.Run(name, func(t *testing.T) {
			got, _ := write(t, func(w http.ResponseWriter) { writer(w, ErrorInvalidRequest, conflict) })
			require.Equal(t, conflict.Error(), got.Errors[0].Message, "the message must not change")
			require.Equal(t, map[string]interface{}{
				"code":   ErrorInvalidRequest,
				"reason": AbortReasonConflict,
				"domain": AbortErrorInfoDomain,
			}, got.Errors[0].Extensions)

			for _, err := range []error{uncategorized, plain} {
				got, _ := write(t, func(w http.ResponseWriter) { writer(w, ErrorInvalidRequest, err) })
				require.Equal(t, err.Error(), got.Errors[0].Message)
				require.Equal(t, map[string]interface{}{"code": ErrorInvalidRequest},
					got.Errors[0].Extensions, "only an abort with a category adds to extensions")
			}
		})
	}

	// For an error with no abort category the new writers produce the same bytes as the ones they
	// stand beside, so switching a call site over changes nothing for other errors.
	_, fromError := write(t, func(w http.ResponseWriter) {
		SetStatusFromError(w, ErrorInvalidRequest, plain)
	})
	_, fromMessage := write(t, func(w http.ResponseWriter) {
		SetStatus(w, ErrorInvalidRequest, plain.Error())
	})
	require.Equal(t, fromMessage, fromError)

	withData, fromErrorWithData := write(t, func(w http.ResponseWriter) {
		SetStatusWithDataFromError(w, ErrorInvalidRequest, plain)
	})
	_, fromMessageWithData := write(t, func(w http.ResponseWriter) {
		SetStatusWithData(w, ErrorInvalidRequest, plain.Error())
	})
	require.Equal(t, fromMessageWithData, fromErrorWithData)
	require.Equal(t, "null", string(withData.Data), "the data key must stay present and null")
}
