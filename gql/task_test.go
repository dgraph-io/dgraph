//go:build gql_experiment

/*
 * SPDX-License-Identifier: Apache-2.0
 */

package gql_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dgraph-io/dgraph/v25/gql"
	"github.com/dgraph-io/dgraph/v25/protos/pb"
	"github.com/dgraph-io/dgraph/v25/worker"
	"github.com/dgraph-io/dgraph/v25/x"
)

// TestReadScope tests the fields and timestamp attached to each task.
// A clerk must see only the verified bookings, even if a different graph
// has a matching field. Unscoped DQL requests must bypass the observer.
func TestReadScope(t *testing.T) {
	calls := 0
	ctx := gql.ObserveTasks(t.Context(), func(context.Context) { calls++ })
	_, scoped := gql.ReadForTask(ctx)
	require.False(t, scoped)
	require.Zero(t, calls)

	for _, link := range []string{"booked", "on_street"} {
		read, ok := gql.ReadForTask(gql.WithRead(ctx, 7, 42, link))
		require.True(t, ok)
		for _, name := range []string{"dgraph.type", link} {
			attr := x.NamespaceAttr(7, name)
			require.True(t, read.Allows(&pb.Query{Attr: attr, ReadTs: 42}))
			require.False(t, read.Allows(&pb.Query{Attr: attr, ReadTs: 41}))
			require.False(t, read.Allows(&pb.Query{Attr: attr, ReadTs: 42, Reverse: true}))
			require.False(t, read.Allows(&pb.Query{Attr: x.NamespaceAttr(8, name), ReadTs: 42}))
		}
		require.False(t, read.Allows(&pb.Query{Attr: x.NamespaceAttr(7, "name"), ReadTs: 42}))
	}
	require.Equal(t, 2, calls)
}

// TestReadCancellation tests the handoff from the GQL scope to the worker.
// When a clerk cancels before dispatch, the worker must stop before looking
// up the booking tablet and return no partial list of tickets.
func TestReadCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	scoped := gql.WithRead(ctx, 7, 42, "booked")
	req := gql.ObserveTasks(scoped, func(context.Context) { cancel() })
	result, err := worker.ProcessTaskOverNetwork(req, &pb.Query{
		Attr: x.NamespaceAttr(7, "booked"), ReadTs: 42,
	})
	require.ErrorIs(t, err, context.Canceled)
	require.Nil(t, result)
}
