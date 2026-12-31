/*
 * SPDX-FileCopyrightText: © 2017-2026 Istari Digital, Inc.
 * SPDX-License-Identifier: Apache-2.0
 */

package x

import (
	"strings"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// This file is the single source for what the server tells a client about why it aborted a
// transaction: the categories, the value used when there is none, and the domain of the error
// detail that carries the category. abort_reasons.json is generated from it, so that each client
// library can test its own copy of these strings against one file. After changing anything here,
// regenerate it:
//
//go:generate go test . -run ^TestAbortReasonsFile$ -count=1 -update-abort-reasons

// Abort reason categories. Zero puts one of these in front of the abort message it returns
// ("<category>: Transaction has been aborted. Please retry. ...", see abortReason in
// dgraph/cmd/zero/oracle.go) and attaches the same string to the status as the reason of an
// ErrorInfo detail (AbortStatus). The Alpha passes that detail on to the client and uses the
// category as the reason label on txn_aborts_total (AbortCategory). They are a published contract,
// so a value here must never be changed or reused. A new category needs a row in abortReasonTable
// as well; TestAbortReasonTableIsComplete fails until it has one.
const (
	AbortReasonConflict      = "conflict"
	AbortReasonStaleStartTs  = "stale-startts"
	AbortReasonPredicateMove = "predicate-move"

	// AbortReasonUnknown stands for an abort with no category this build knows: one a Zero from
	// before abort reasons decided, one the Zero declined to categorize because no published
	// category fits, or one with a category newer than this build. The server never sends it: Zero
	// puts no prefix on such a message and the Alpha attaches no detail. It is the value the Alpha
	// counts such an abort under in txn_aborts_total, and the value the clients report for it.
	AbortReasonUnknown = "unknown"
)

// AbortErrorInfoDomain is the domain of the ErrorInfo detail that carries an abort's category. A
// client finds the detail by this domain, reads the category from its reason, and falls back to the
// prefix on the status message when there is no such detail, which is the case for an abort without
// a category and for a server that predates the detail.
const AbortErrorInfoDomain = "dgraph.io"

// abortReasonRow is one row of the category table.
type abortReasonRow struct {
	Category string `json:"category"`
	Meaning  string `json:"meaning"`
}

// abortReasonTable lists every category Zero can report, in the order they were published.
// ParseAbortReason recognizes exactly these, and abort_reasons.json is generated from them.
var abortReasonTable = []abortReasonRow{
	{AbortReasonConflict,
		"Another transaction committed to one of the same keys first."},
	{AbortReasonStaleStartTs,
		"The transaction's start timestamp is older than the oldest one Zero can still validate."},
	{AbortReasonPredicateMove,
		"A predicate the transaction touched is being moved between groups, or finished moving " +
			"while the transaction was open."},
}

// abortReasonUnknownRow describes AbortReasonUnknown, which is not a category Zero reports.
var abortReasonUnknownRow = abortReasonRow{AbortReasonUnknown,
	"The server reported no category, or one this reader does not know."}

// ParseAbortReason returns the category of a server-decided abort from its message, and
// AbortReasonUnknown if the message has no category or one this build does not know. It reads the
// message the way the Go, Java and Python clients do, so the Alpha reports an abort under the same
// category a client derives from the message: only the first colon delimits the category, because
// the detail after it can contain colons too, and matching ignores case and surrounding whitespace.
//
// The result is always a category from abortReasonTable or AbortReasonUnknown, never text taken
// from the message. That keeps it safe to use as a metric label, where an open-ended value would
// create a time series per value.
func ParseAbortReason(msg string) string {
	code, _, _ := strings.Cut(msg, ":")
	code = strings.ToLower(strings.TrimSpace(code))
	if isAbortCategory(code) {
		return code
	}
	return AbortReasonUnknown
}

// isAbortCategory reports whether category is one of the rows of abortReasonTable.
func isAbortCategory(category string) bool {
	for _, row := range abortReasonTable {
		if row.Category == category {
			return true
		}
	}
	return false
}

// AbortStatus returns the status Zero sends for a server-decided abort: codes.Aborted with msg as
// its message, and the category as an ErrorInfo detail whose reason is the category and whose
// domain is AbortErrorInfoDomain. The detail is what the Alpha and the clients read the category
// from, so the category does not depend on the wording of the message.
//
// When category is not a row of abortReasonTable, which is the case for an abort no published
// category fits, the status carries no detail. A reader that finds none falls back to the prefix on
// the message, and finds none there either.
func AbortStatus(category, msg string) *status.Status {
	st := status.New(codes.Aborted, msg)
	if !isAbortCategory(category) {
		return st
	}
	return withAbortErrorInfo(st, category)
}

// AbortCategory returns the category of a codes.Aborted status as the Alpha counts it: the reason
// of its ErrorInfo detail when it carries one, and otherwise the prefix on its message, which is
// all a Zero from before the detail sends. Like ParseAbortReason, the result is always a category
// from abortReasonTable or AbortReasonUnknown, so a category newer than this build is unknown.
func AbortCategory(st *status.Status) string {
	if info := abortErrorInfo(st); info != nil {
		if isAbortCategory(info.GetReason()) {
			return info.GetReason()
		}
		return AbortReasonUnknown
	}
	return ParseAbortReason(st.Message())
}

// WithAbortErrorInfo makes sure an abort from Zero carries the ErrorInfo detail before the Alpha
// passes it on. A Zero that attaches the detail itself (AbortStatus) is the normal case, and st is
// returned as it is. A Zero from before the detail sends the category only as the prefix on the
// message, so for that status the detail is built here from the prefix. Either way the client gets
// the detail, and the HTTP handlers can report it too (SetStatusFromError). The code and the
// message are never changed.
//
// st is also returned as it is when it is not a codes.Aborted status, and when its message has no
// category this build knows. So an abort without a category carries no detail, and a client that
// finds none falls back to the prefix on the message.
func WithAbortErrorInfo(st *status.Status) *status.Status {
	if st.Code() != codes.Aborted || abortErrorInfo(st) != nil {
		return st
	}
	category := ParseAbortReason(st.Message())
	if category == AbortReasonUnknown {
		return st
	}
	return withAbortErrorInfo(st, category)
}

func withAbortErrorInfo(st *status.Status, category string) *status.Status {
	detailed, err := st.WithDetails(
		&errdetails.ErrorInfo{Reason: category, Domain: AbortErrorInfoDomain})
	if err != nil {
		// The detail could not be encoded. The message still carries the category, so return the
		// status without it and let the reader fall back to the prefix.
		return st
	}
	return detailed
}

// AbortErrorInfo returns the ErrorInfo detail that names the abort category of err, or nil if err
// carries none. It finds the detail through wrapping, because gRPC keeps the details of a
// status that has been wrapped.
func AbortErrorInfo(err error) *errdetails.ErrorInfo {
	if err == nil {
		return nil
	}
	st, ok := status.FromError(err)
	if !ok {
		return nil
	}
	return abortErrorInfo(st)
}

func abortErrorInfo(st *status.Status) *errdetails.ErrorInfo {
	for _, detail := range st.Details() {
		if info, ok := detail.(*errdetails.ErrorInfo); ok && info.GetDomain() == AbortErrorInfoDomain {
			return info
		}
	}
	return nil
}
