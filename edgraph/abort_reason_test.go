/*
 * SPDX-FileCopyrightText: © 2017-2026 Istari Digital, Inc.
 * SPDX-License-Identifier: Apache-2.0
 */

package edgraph

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/dgraph-io/dgo/v250"
	"github.com/dgraph-io/dgo/v250/protos/api"
	"github.com/dgraph-io/dgraph/v25/hooks"
	"github.com/dgraph-io/dgraph/v25/x"
)

// TestCommitOrAbortKeepsAbortErrorInfo runs the explicit-commit handler against a stand-in Zero and
// checks what a client receives for every way a commit can end. The category reaches the client as
// an ErrorInfo detail that the worker attaches to the status, so this handler must return that
// status as it is: rebuilding it from the code and the message would drop the detail.
func TestCommitOrAbortKeepsAbortErrorInfo(t *testing.T) {
	const legacy = "Transaction has been aborted. Please retry"

	x.UpdateHealthStatus(true)
	t.Cleanup(func() { x.UpdateHealthStatus(false) })
	aclEnabled := x.WorkerConfig.AclEnabled
	x.WorkerConfig.AclEnabled = false
	t.Cleanup(func() { x.WorkerConfig.AclEnabled = aclEnabled })

	// Stand in for Zero: every commit gets whatever reply the test case sets.
	var reply func(tc *api.TxnContext) (*api.TxnContext, error)
	previous := hooks.GetConfig()
	hooks.Enable(&hooks.Config{ZeroHooks: hooks.ZeroHooksFns{
		CommitOrAbortFn: func(_ context.Context, tc *api.TxnContext) (*api.TxnContext, error) {
			return reply(tc)
		},
	}})
	// Enable(nil) is how hooks are switched off, so this restores either state.
	t.Cleanup(func() { hooks.Enable(previous) })

	aborted := func(msg string) func(*api.TxnContext) (*api.TxnContext, error) {
		return func(*api.TxnContext) (*api.TxnContext, error) {
			return nil, status.Error(codes.Aborted, msg)
		}
	}
	abortedWithoutError := func(tc *api.TxnContext) (*api.TxnContext, error) {
		return &api.TxnContext{StartTs: tc.StartTs, Aborted: true}, nil
	}

	for _, tc := range []struct {
		name    string
		discard bool // the client called Discard
		reply   func(*api.TxnContext) (*api.TxnContext, error)
		// wantCode and wantMsg are the status the client must receive. wantMsg is exactly what Zero
		// sent, because the detail is an addition and must not change the message.
		wantCode codes.Code
		wantMsg  string
		// wantDetail is the category of the ErrorInfo detail; empty means there must be none.
		wantDetail string
	}{
		{
			name:       "write-write conflict",
			reply:      aborted("conflict: " + legacy + ". Another transaction committed"),
			wantCode:   codes.Aborted,
			wantMsg:    "conflict: " + legacy + ". Another transaction committed",
			wantDetail: x.AbortReasonConflict,
		},
		{
			name:       "stale start timestamp",
			reply:      aborted("stale-startts: " + legacy + ". Its start timestamp is older"),
			wantCode:   codes.Aborted,
			wantMsg:    "stale-startts: " + legacy + ". Its start timestamp is older",
			wantDetail: x.AbortReasonStaleStartTs,
		},
		{
			name: "predicate move",
			reply: aborted("predicate-move: " + legacy +
				". Mutation done in group: 1. Predicate name assigned to 2"),
			wantCode: codes.Aborted,
			wantMsg: "predicate-move: " + legacy +
				". Mutation done in group: 1. Predicate name assigned to 2",
			wantDetail: x.AbortReasonPredicateMove,
		},
		{
			// No category, so no detail: the client falls back to the message, which has no prefix.
			name:     "abort the Zero declined to categorize",
			reply:    aborted(legacy + ". Tablet for name is nil"),
			wantCode: codes.Aborted,
			wantMsg:  legacy + ". Tablet for name is nil",
		},
		{
			name:     "abort with no error, as an older Zero sends it",
			reply:    abortedWithoutError,
			wantCode: codes.Aborted,
			wantMsg:  dgo.ErrAborted.Error(),
		},
		{
			name:     "client discard is not a server abort",
			discard:  true,
			reply:    abortedWithoutError,
			wantCode: codes.OK,
		},
		{
			name: "an error that is not an abort",
			reply: func(*api.TxnContext) (*api.TxnContext, error) {
				return nil, status.Error(codes.Unavailable, "Only leader can decide to commit or abort")
			},
			wantCode: codes.Unavailable,
			wantMsg:  "Only leader can decide to commit or abort",
		},
		{
			name: "successful commit",
			reply: func(tc *api.TxnContext) (*api.TxnContext, error) {
				return &api.TxnContext{StartTs: tc.StartTs, CommitTs: tc.StartTs + 1}, nil
			},
			wantCode: codes.OK,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reply = tc.reply
			_, err := (&Server{}).CommitOrAbort(context.Background(),
				&api.TxnContext{StartTs: 10, Aborted: tc.discard})

			require.Equal(t, tc.wantCode, status.Code(err))
			if tc.wantCode != codes.OK {
				require.Equal(t, tc.wantMsg, status.Convert(err).Message())
			}
			detail := x.AbortErrorInfo(err)
			if tc.wantDetail == "" {
				require.Nil(t, detail)
				return
			}
			require.NotNil(t, detail)
			require.Equal(t, tc.wantDetail, detail.GetReason())
			require.Equal(t, x.AbortErrorInfoDomain, detail.GetDomain())
		})
	}
}
