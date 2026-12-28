//go:build gql_experiment

/*
 * SPDX-License-Identifier: Apache-2.0
 */

package worker

import (
	"context"

	"github.com/dgraph-io/dgraph/v25/acl"
	"github.com/dgraph-io/dgraph/v25/gql"
	"github.com/dgraph-io/dgraph/v25/protos/pb"
	"github.com/dgraph-io/dgraph/v25/x"
)

func taskGroup(ctx context.Context, q *pb.Query) (gid uint32, localOnly bool, err error) {
	read, ok := gql.ReadForTask(ctx)
	if !ok {
		gid, err = groups().BelongsToReadOnly(q.Attr, q.ReadTs)
		return gid, false, err
	}
	if err := ctx.Err(); err != nil {
		return 0, true, err
	}
	if !read.Allows(q) {
		return 0, true, errUnservedTablet
	}

	// A miss must neither ask Zero nor become an empty DQL result.
	g := groups()
	g.RLock()
	defer g.RUnlock()
	tablet := g.tablets[q.Attr]
	if tablet == nil || tablet.Remove || tablet.Predicate != q.Attr || tablet.MoveTs > q.ReadTs ||
		tablet.GroupId == 0 || !g.ServesGroup(tablet.GroupId) {
		return 0, true, errUnservedTablet
	}
	return tablet.GroupId, true, nil
}

// CanReadGQL checks the fixed read's two predicates under one policy version.
// A cold cache must fail closed without a refresh or a new timestamp request.
func (cache *AclCache) CanReadGQL(ns uint64, groups []string, predicate string) bool {
	if cache == nil || !gql.IsLink(predicate) {
		return false
	}
	cache.RLock()
	defer cache.RUnlock()
	granted := func(attr string) bool {
		return hasRequiredAccess(cache.predPerms[x.NamespaceAttr(ns, attr)], groups, acl.Read)
	}
	return cache.loaded && (granted(accessAllPredicate) || (granted(gql.TypePredicate) && granted(predicate)))
}
