//go:build gql_experiment

/*
 * SPDX-License-Identifier: Apache-2.0
 */

package worker

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dgraph-io/dgraph/v25/acl"
)

// TestFerryReadPolicy tests both permissions at a single point in time.
// A clerk may print tickets only while both grants apply together. Switching
// between two partial grants must never expose bookings.
func TestFerryReadPolicy(t *testing.T) {
	resetAclCacheForTest(t)
	const ns = 7
	cache := AclCachePtr
	clerk := []string{"desk", "crew"}
	grant := func(group, predicate string) acl.Group {
		return acl.Group{GroupID: group, Rules: []acl.Acl{{Predicate: predicate, Perm: acl.Read.Code}}}
	}
	types := grant("desk", "dgraph.type")
	links := grant("crew", "booked")
	cache.Update(ns, []acl.Group{types, links})
	require.False(t, cache.CanReadGQL(ns, clerk, "booked"))
	require.False(t, cache.Loaded())
	cache.Set()
	require.True(t, cache.CanReadGQL(ns, clerk, "booked"))
	require.False(t, cache.CanReadGQL(ns, clerk[:1], "booked"))
	require.False(t, cache.CanReadGQL(ns, clerk[1:], "booked"))
	require.False(t, cache.CanReadGQL(ns+1, clerk, "booked"))
	require.False(t, cache.CanReadGQL(ns, clerk, "on_street"))
	cache.Update(ns, []acl.Group{types, grant("crew", "on_street")})
	require.True(t, cache.CanReadGQL(ns, clerk, "on_street"))
	require.False(t, cache.CanReadGQL(ns, clerk, "booked"))
	require.False(t, cache.CanReadGQL(ns, clerk[:1], "on_street"))
	require.False(t, cache.CanReadGQL(ns, clerk[1:], "on_street"))
	cache.Update(ns, []acl.Group{grant("crew", accessAllPredicate)})
	require.True(t, cache.CanReadGQL(ns, clerk, "booked"))
	require.False(t, cache.CanReadGQL(ns, clerk, "unknown"))
	require.False(t, cache.CanReadGQL(ns, nil, "booked"))
	cache.reset()
	require.False(t, cache.CanReadGQL(ns, clerk, "booked"))

	// Each policy grants only one predicate. A reader must never combine them.
	cache.Update(ns, []acl.Group{types})
	cache.Set()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 1000 {
			cache.Update(ns, []acl.Group{links})
			cache.Update(ns, []acl.Group{types})
		}
	}()
	defer func() { <-done }()
	for range 10000 {
		require.False(t, cache.CanReadGQL(ns, clerk, "booked"))
	}
}
