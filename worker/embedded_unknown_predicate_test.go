/*
 * SPDX-FileCopyrightText: © 2017-2026 Istari Digital, Inc.
 * SPDX-License-Identifier: Apache-2.0
 */

package worker

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dgraph-io/badger/v4"
	"github.com/dgraph-io/dgraph/v25/hooks"
	"github.com/dgraph-io/dgraph/v25/posting"
	"github.com/dgraph-io/dgraph/v25/protos/pb"
	"github.com/dgraph-io/dgraph/v25/schema"
	"github.com/dgraph-io/dgraph/v25/x"
)

// Embedded mode has no Zero to ask about a predicate, so it must give the answers Zero would.
func TestEmbeddedUnknownPredicate(t *testing.T) {
	ps, err := badger.OpenManaged(badger.DefaultOptions(t.TempDir()))
	require.NoError(t, err)

	oldStore, oldGroups := pstore, gr
	gr = &groupi{tablets: make(map[string]*pb.Tablet)}
	InitForLite(ps)
	schema.Init(ps)
	posting.Init(ps, 0, false)
	hooks.Enable(&hooks.Config{ZeroHooks: hooks.ZeroHooksFns{}})
	defer func() {
		hooks.Disable()
		posting.Cleanup()
		pstore, gr = oldStore, oldGroups
		if oldStore != nil {
			posting.Init(oldStore, 0, false)
			schema.Init(oldStore)
		}
		require.NoError(t, ps.Close())
	}()

	// A read sent to the wrong group retries until its context ends.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	unknown := x.AttrInRootNamespace("unknown")
	known := x.AttrInRootNamespace("known")
	require.NoError(t, schema.ParseBytes([]byte(`known: string .`), 1))

	// Query processing turns this error into an empty result.
	_, err = ProcessTaskOverNetwork(ctx, &pb.Query{Attr: unknown, ReadTs: 1})
	require.ErrorIs(t, err, errNonExistentTablet)

	_, err = SortOverNetwork(ctx, &pb.SortMessage{Order: []*pb.Order{{Attr: unknown}}, ReadTs: 1})
	require.ErrorContains(t, err, "Cannot sort by unknown attribute unknown")

	nodes, err := GetSchemaOverNetwork(ctx, &pb.SchemaRequest{
		Predicates: []string{known, unknown}, Fields: []string{"type"},
	})
	require.NoError(t, err)
	require.Len(t, nodes, 1)
	require.Equal(t, known, nodes[0].Predicate)

	// A read must not register the predicate, but a write assigns it to the only group.
	gid, err := groups().BelongsToReadOnly(unknown, 0)
	require.NoError(t, err)
	require.Zero(t, gid)
	gid, err = groups().BelongsTo(unknown)
	require.NoError(t, err)
	require.Equal(t, embeddedDefaultGroup, gid)
}
