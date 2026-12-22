//go:build integration2

/*
 * SPDX-FileCopyrightText: © 2017-2026 Istari Digital, Inc.
 * SPDX-License-Identifier: Apache-2.0
 */

package main

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/dgraph-io/dgo/v250/protos/api"
	"github.com/dgraph-io/dgraph/v25/dgraphtest"
	"github.com/stretchr/testify/require"
)

func TestDropRemovesTabletsFromZero(t *testing.T) {
	for _, tc := range []struct {
		name     string
		withData bool
		dropAll  bool
	}{
		{name: "drop_attr_with_data", withData: true},
		{name: "drop_attr_schema_only"},
		{name: "drop_all", withData: true, dropAll: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, err := dgraphtest.NewLocalCluster(dgraphtest.NewClusterConfig())
			require.NoError(t, err)
			defer func() { c.Cleanup(t.Failed()) }()
			require.NoError(t, c.Start())

			dg, cleanup, err := c.Client()
			require.NoError(t, err)
			defer cleanup()

			const pred = "tablet_drop_target"
			const other = "tablet_drop_other"
			require.NoError(t, dg.SetupSchema(pred+": string .\n"+other+": string ."))
			if tc.withData {
				_, err = dg.Mutate(&api.Mutation{
					SetNquads: []byte(`_:a <tablet_drop_target> "before" .`),
					CommitNow: true,
				})
				require.NoError(t, err)
			}
			state, err := c.GetZeroState(0)
			require.NoError(t, err)
			_, exists := state.TabletGroup("0-" + pred)
			require.True(t, exists, "target tablet must exist before drop")
			_, exists = state.TabletGroup("0-" + other)
			require.True(t, exists, "schema-only tablet must exist before drop")

			if tc.dropAll {
				require.NoError(t, dg.DropAll())
			} else {
				require.NoError(t, dg.DropPredicate(pred))
			}
			require.Eventually(t, func() bool {
				state, err := c.GetZeroState(0)
				if err != nil {
					return false
				}
				_, targetExists := state.TabletGroup("0-" + pred)
				_, otherExists := state.TabletGroup("0-" + other)
				return !targetExists && otherExists == !tc.dropAll
			}, 30*time.Second, 200*time.Millisecond, "Zero retained a dropped tablet or lost an unrelated tablet")

			require.NoError(t, dg.SetupSchema(pred+": string ."))
			_, err = dg.Mutate(&api.Mutation{
				SetNquads: []byte(`_:b <tablet_drop_target> "after" .`),
				CommitNow: true,
			})
			require.NoError(t, err)
			resp, err := dg.Query(`{ q(func: has(tablet_drop_target)) { tablet_drop_target } }`)
			require.NoError(t, err)
			require.JSONEq(t, `{"q":[{"tablet_drop_target":"after"}]}`, string(resp.GetJson()))
			state, err = c.GetZeroState(0)
			require.NoError(t, err)
			_, exists = state.TabletGroup("0-" + pred)
			require.True(t, exists, "recreated predicate must have a tablet")
		})
	}
}

func TestDropTabletRecreateInAnotherGroup(t *testing.T) {
	conf := dgraphtest.NewClusterConfig().WithNumAlphas(2).WithNumZeros(1).WithReplicas(1)
	c, err := dgraphtest.NewLocalCluster(conf)
	require.NoError(t, err)
	defer func() { c.Cleanup(t.Failed()) }()
	require.NoError(t, c.Start())

	first, cleanFirst, err := c.AlphaClient(0)
	require.NoError(t, err)
	defer cleanFirst()
	second, cleanSecond, err := c.AlphaClient(1)
	require.NoError(t, err)
	defer cleanSecond()
	require.NoError(t, first.SetupSchema("tablet_cross_group: string ."))
	require.NoError(t, second.SetupSchema("tablet_unrelated: string ."))

	const target = "0-tablet_cross_group"
	const other = "0-tablet_unrelated"
	state, err := c.GetZeroState(0)
	require.NoError(t, err)
	oldGroup, found := state.TabletGroup(target)
	require.True(t, found)
	otherGroup, found := state.TabletGroup(other)
	require.True(t, found)
	require.NotEqual(t, oldGroup, otherGroup)

	require.NoError(t, second.DropPredicate("tablet_cross_group"))
	state, err = c.GetZeroState(0)
	require.NoError(t, err)
	_, found = state.TabletGroup(target)
	require.False(t, found)
	_, found = state.TabletGroup(other)
	require.True(t, found)

	require.NoError(t, second.SetupSchema("tablet_cross_group: string ."))
	_, err = second.Mutate(&api.Mutation{
		SetNquads: []byte(`_:x <tablet_cross_group> "new" .`),
		CommitNow: true,
	})
	require.NoError(t, err)
	state, err = c.GetZeroState(0)
	require.NoError(t, err)
	newGroup, found := state.TabletGroup(target)
	require.True(t, found)
	require.Equal(t, otherGroup, newGroup)

	// A crash/replay of the former owner must not allocate a tablet from its
	// pre-drop schema Raft entries.
	require.NoError(t, c.KillAlpha(0))
	require.NoError(t, c.StartAlpha(0))
	require.Eventually(t, func() bool {
		resp, err := first.Query(`{ q(func: has(tablet_cross_group)) { tablet_cross_group } }`)
		if err != nil {
			return false
		}
		var result struct {
			Q []map[string]string `json:"q"`
		}
		return json.Unmarshal(resp.GetJson(), &result) == nil &&
			len(result.Q) == 1 && result.Q[0]["tablet_cross_group"] == "new"
	}, time.Minute, time.Second)
	state, err = c.GetZeroState(0)
	require.NoError(t, err)
	group, found := state.TabletGroup(target)
	require.True(t, found)
	require.Equal(t, newGroup, group)
}
