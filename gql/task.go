//go:build gql_experiment

/*
 * SPDX-License-Identifier: Apache-2.0
 */

package gql

import (
	"context"

	"github.com/dgraph-io/dgraph/v25/protos/pb"
	"github.com/dgraph-io/dgraph/v25/x"
)

type readKey struct{}
type observerKey struct{}

// Read limits a worker task to the graph and snapshot verified at setup.
type Read struct {
	ns, ts uint64
	link   string
}

// WithRead scopes task routing. It grants no permissions.
func WithRead(ctx context.Context, ns, ts uint64, link string) context.Context {
	return context.WithValue(ctx, readKey{}, Read{ns: ns, ts: ts, link: link})
}

// ObserveTasks lets isolated tests pause a read at dispatch and execution.
func ObserveTasks(ctx context.Context, visit func(context.Context)) context.Context {
	return context.WithValue(ctx, observerKey{}, visit)
}

// ReadForTask reports whether the task belongs to the experiment. Notify
// the observer only for a scoped read, before the worker checks cancellation.
func ReadForTask(ctx context.Context) (Read, bool) {
	read, ok := ctx.Value(readKey{}).(Read)
	if ok {
		if visit, _ := ctx.Value(observerKey{}).(func(context.Context)); visit != nil {
			visit(ctx)
		}
	}
	return read, ok
}

// Allows limits each lookup to forward reads of the two mapped fields.
// An unknown link must also deny access to the shared type field.
func (r Read) Allows(q *pb.Query) bool {
	return r.ts != 0 && q.ReadTs == r.ts && !q.Reverse && IsLink(r.link) &&
		(q.Attr == x.NamespaceAttr(r.ns, TypePredicate) || q.Attr == x.NamespaceAttr(r.ns, r.link))
}
