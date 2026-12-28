//go:build gql_experiment

/*
 * SPDX-License-Identifier: Apache-2.0
 */

package edgraph

import (
	"context"
	"errors"
	"sync/atomic"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/dgraph-io/dgo/v250/protos/api"
	"github.com/dgraph-io/dgraph/v25/gql"
	"github.com/dgraph-io/dgraph/v25/posting"
	"github.com/dgraph-io/dgraph/v25/worker"
	"github.com/dgraph-io/dgraph/v25/x"
)

// ReadGQL accepts no caller-supplied DQL or transaction options. The
// private context marker applies only to this one authenticated operation.
func (s *Server) ReadGQL(ctx context.Context, ns, ts uint64, hash string, m gql.Mapping) (*api.Response, error) {
	selection := m.Selection()
	if selection == "" || ts == 0 || hash == "" || ts > posting.Oracle().MaxAssigned() ||
		getAuthMode(ctx) != NeedAuthorize || x.IsRootNsOperation(ctx) ||
		!x.WorkerConfig.AclEnabled || x.TenantResolverInstalled() {
		return nil, errors.New("GQL snapshot unavailable")
	}
	ctx = context.WithValue(ctx, gqlTenantKey{}, gqlPolicy{ns, m.Predicate})
	ctx = gql.WithRead(ctx, ns, ts, m.Predicate)
	return s.QueryNoGrpc(ctx, &api.Request{
		Query:    "{ " + selection + " }",
		ReadOnly: true, StartTs: ts, Hash: hash,
	})
}

// GQLPendingQueries lets the isolated test observe real admission and release.
func GQLPendingQueries() int64 { return atomic.LoadInt64(&pendingQueries) }

// Only the fixed, server-owned read in gql.go sets this private key.
type gqlTenantKey struct{}
type gqlPolicy struct {
	ns        uint64
	predicate string
}

func isGQLRead(ctx context.Context) bool {
	_, ok := ctx.Value(gqlTenantKey{}).(gqlPolicy)
	return ok
}

func authorizeGQLRead(ctx context.Context) (bool, error) {
	// This fixed query cannot tolerate ordinary DQL field removal. Decide
	// both predicate grants together, before any filtering or cache refresh.
	if want, ok := ctx.Value(gqlTenantKey{}).(gqlPolicy); ok {
		user, ok := userDataFromPrincipal(ctx)
		ns, err := x.ExtractNamespace(ctx)
		if !ok || err != nil || ns != want.ns || user.namespace != ns || user.userId == "" ||
			!x.WorkerConfig.AclEnabled || worker.Config.AclSecretKey == nil ||
			accessController.Load() != nil || x.IsSuperAdmin(user.groupIds) ||
			!worker.AclCachePtr.CanReadGQL(ns, user.groupIds, want.predicate) {
			return true, status.Error(codes.PermissionDenied, "GQL read denied")
		}
		return true, nil
	}

	return false, nil
}
