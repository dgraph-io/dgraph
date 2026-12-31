/*
 * SPDX-FileCopyrightText: © 2017-2026 Istari Digital, Inc.
 * SPDX-License-Identifier: Apache-2.0
 */

package worker

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.opencensus.io/stats/view"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/dgraph-io/dgo/v250"
	"github.com/dgraph-io/dgo/v250/protos/api"
	"github.com/dgraph-io/dgraph/v25/hooks"
	"github.com/dgraph-io/dgraph/v25/x"
)

// txnAbortsByReason reads txn_aborts_total as the exporter sees it: one count per value of the
// reason label. A count recorded without the label shows up under the empty string.
func txnAbortsByReason(t *testing.T) map[string]int64 {
	t.Helper()
	rows, err := view.RetrieveData(x.TxnAborts.Name())
	require.NoError(t, err)
	counts := make(map[string]int64)
	for _, row := range rows {
		reason := ""
		for _, tg := range row.Tags {
			if tg.Key == x.KeyReason {
				reason = tg.Value
			}
		}
		data, ok := row.Data.(*view.CountData)
		require.True(t, ok, "txn_aborts_total must stay a count")
		counts[reason] += data.Value
	}
	return counts
}

// TestCommitOverNetworkAbortMetric checks, for every way a commit can end, which reason the abort is
// counted under in txn_aborts_total and which category the returned error carries as an ErrorInfo
// detail. Outcomes that are not server-decided aborts must be neither counted nor given a detail.
func TestCommitOverNetworkAbortMetric(t *testing.T) {
	const legacy = "Transaction has been aborted. Please retry"

	// Stand in for Zero: every commit gets whatever reply the test case sets.
	var reply func(tc *api.TxnContext) (*api.TxnContext, error)
	previous := hooks.GetConfig()
	hooks.Enable(&hooks.Config{ZeroHooks: hooks.ZeroHooksFns{
		CommitOrAbortFn: func(_ context.Context, tc *api.TxnContext) (*api.TxnContext, error) {
			return reply(tc)
		},
	}})
	// Enable(nil) is how hooks are switched off, so this restores either state.
	defer hooks.Enable(previous)

	// sent is the message of the last Aborted status the stand-in Zero returned.
	var sent string
	aborted := func(msg string) func(*api.TxnContext) (*api.TxnContext, error) {
		return func(*api.TxnContext) (*api.TxnContext, error) {
			sent = msg
			return nil, status.Error(codes.Aborted, msg)
		}
	}

	for _, tc := range []struct {
		name    string
		discard bool // the client called Discard
		reply   func(*api.TxnContext) (*api.TxnContext, error)
		// wantReason is the label the abort must be counted under; empty means it must not be
		// counted as a server abort at all.
		wantReason string
		// wantDetail is the category the returned error must carry as an ErrorInfo detail, whether
		// Zero attached it or the Alpha built it from the prefix an older Zero sent; empty means it
		// must carry none, which is how an abort without a category is returned.
		wantDetail string
		// wantErr checks the error CommitOverNetwork returns, which this change must not alter.
		wantErr func(t *testing.T, err error)
	}{
		{
			name:       "write-write conflict",
			reply:      aborted("conflict: " + legacy + ". Another transaction committed to one of the same keys"),
			wantReason: x.AbortReasonConflict,
			wantDetail: x.AbortReasonConflict,
		},
		{
			name:       "stale start timestamp",
			reply:      aborted("stale-startts: " + legacy + ". Its start timestamp is older"),
			wantReason: x.AbortReasonStaleStartTs,
			wantDetail: x.AbortReasonStaleStartTs,
		},
		{
			name: "predicate move",
			reply: aborted("predicate-move: " + legacy +
				". Mutation done in group: 1. Predicate name assigned to 2"),
			wantReason: x.AbortReasonPredicateMove,
			wantDetail: x.AbortReasonPredicateMove,
		},
		{
			name:       "abort the Zero declined to categorize",
			reply:      aborted(legacy + ". Tablet for name is nil"),
			wantReason: x.AbortReasonUnknown,
		},
		{
			// The label must never take its value from the message: a category this build does
			// not know is counted as unknown, not under a new label value. It gets no detail
			// either, so the client reads the category from the message, which it may know.
			name:       "category this build does not know",
			reply:      aborted("predicate-unavailable: " + legacy + ". Predicate \"name\" is not served"),
			wantReason: x.AbortReasonUnknown,
		},
		{
			// A current Zero attaches the detail itself. The Alpha passes it on and counts the
			// abort under it.
			name: "detail attached by Zero",
			reply: func(*api.TxnContext) (*api.TxnContext, error) {
				sent = "conflict: " + legacy + ". Another transaction committed"
				return nil, x.AbortStatus(x.AbortReasonConflict, sent).Err()
			},
			wantReason: x.AbortReasonConflict,
			wantDetail: x.AbortReasonConflict,
		},
		{
			// The category must not depend on the wording of the message: with the detail present
			// the Alpha does not read the message at all.
			name: "detail attached by Zero, message without a prefix",
			reply: func(*api.TxnContext) (*api.TxnContext, error) {
				sent = "The transaction lost a race and was aborted"
				return nil, x.AbortStatus(x.AbortReasonStaleStartTs, sent).Err()
			},
			wantReason: x.AbortReasonStaleStartTs,
			wantDetail: x.AbortReasonStaleStartTs,
		},
		{
			// A Zero from before abort reasons reports an abort in the reply, with no error.
			name: "abort with no error, as an older Zero sends it",
			reply: func(tc *api.TxnContext) (*api.TxnContext, error) {
				return &api.TxnContext{StartTs: tc.StartTs, Aborted: true}, nil
			},
			wantReason: x.AbortReasonUnknown,
			wantErr: func(t *testing.T, err error) {
				require.Equal(t, dgo.ErrAborted, err)
			},
		},
		{
			name:    "client discard is not a server abort",
			discard: true,
			reply: func(tc *api.TxnContext) (*api.TxnContext, error) {
				return &api.TxnContext{StartTs: tc.StartTs, Aborted: true}, nil
			},
			wantErr: func(t *testing.T, err error) {
				require.Equal(t, dgo.ErrAborted, err)
			},
		},
		{
			name: "an error that is not an abort",
			reply: func(*api.TxnContext) (*api.TxnContext, error) {
				return nil, status.Error(codes.Unavailable, "Only leader can decide to commit or abort")
			},
			wantErr: func(t *testing.T, err error) {
				require.Equal(t, codes.Unavailable, status.Code(err))
			},
		},
		{
			name: "successful commit",
			reply: func(tc *api.TxnContext) (*api.TxnContext, error) {
				return &api.TxnContext{StartTs: tc.StartTs, CommitTs: tc.StartTs + 1}, nil
			},
			wantErr: func(t *testing.T, err error) {
				require.NoError(t, err)
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reply = tc.reply
			before := txnAbortsByReason(t)

			_, err := CommitOverNetwork(context.Background(),
				&api.TxnContext{StartTs: 10, Aborted: tc.discard})
			if tc.wantErr != nil {
				tc.wantErr(t, err)
			} else {
				// A server-decided abort reaches the caller with the Zero's own code and message.
				require.Equal(t, codes.Aborted, status.Code(err))
				require.Equal(t, sent, status.Convert(err).Message(), "the message must not change")
				require.LessOrEqual(t, len(status.Convert(err).Details()), 1,
					"the detail must not be attached twice")
			}

			detail := x.AbortErrorInfo(err)
			if tc.wantDetail == "" {
				require.Nil(t, detail)
			} else {
				require.NotNil(t, detail)
				require.Equal(t, tc.wantDetail, detail.GetReason())
				require.Equal(t, x.AbortErrorInfoDomain, detail.GetDomain())
			}

			after := txnAbortsByReason(t)
			want := make(map[string]int64, len(before)+1)
			for reason, n := range before {
				want[reason] = n
			}
			if tc.wantReason != "" {
				want[tc.wantReason]++
			}
			require.Equal(t, want, after)
			require.Zero(t, after[""], "every abort must be counted under a reason")
		})
	}
}
