//go:build integration2

/*
 * SPDX-FileCopyrightText: © 2017-2026 Istari Digital, Inc.
 * SPDX-License-Identifier: Apache-2.0
 */

package main

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/dgraph-io/dgo/v250/protos/api"
	"github.com/dgraph-io/dgraph/v25/dgraphapi"
	"github.com/dgraph-io/dgraph/v25/dgraphtest"
	"github.com/dgraph-io/dgraph/v25/x"
	"github.com/stretchr/testify/require"
)

func TestSnapshotTranferAfterNewNodeJoins(t *testing.T) {
	conf := dgraphtest.NewClusterConfig().WithNumAlphas(3).WithNumZeros(1).
		WithACL(time.Hour).WithReplicas(3).WithSnapshotConfig(11, time.Second)
	c, err := dgraphtest.NewLocalCluster(conf)
	require.NoError(t, err)
	defer func() { c.Cleanup(t.Failed()) }()

	// start zero
	require.NoError(t, c.StartZero(0))
	require.NoError(t, c.HealthCheck(true))
	require.NoError(t, c.StartAlpha(0))
	require.NoError(t, c.HealthCheck(false))

	hc, err := c.HTTPClient()
	require.NoError(t, err)
	require.NoError(t, hc.LoginIntoNamespace(dgraphapi.DefaultUser, dgraphapi.DefaultPassword, x.RootNamespace))

	gc, cleanup, err := c.Client()
	require.NoError(t, err)
	defer cleanup()
	require.NoError(t, gc.LoginIntoNamespace(context.Background(),
		dgraphapi.DefaultUser, dgraphapi.DefaultPassword, x.RootNamespace))

	prevSnapshotTs, err := hc.GetCurrentSnapshotTs(1)
	require.NoError(t, err)

	dgraphtest.AddData(gc, "name", 1, 20)

	_, err = hc.WaitForSnapshot(1, prevSnapshotTs)
	require.NoError(t, err)

	require.NoError(t, c.StartAlpha(1))
	require.NoError(t, c.StartAlpha(2))

	// Wait for the other alpha nodes to receive the snapshot from the leader alpha.
	// If they are healthy, there should be no issues with the snapshot streaming
	time.Sleep(time.Second)
	require.NoError(t, c.HealthCheck(false))
}

// TestZeroSnapshotTransferAfterNewNodeJoins is TestSnapshotTranferAfterNewNodeJoins for the Zero
// group: one Zero runs alone until it has taken a Raft snapshot, then two more Zeros join. They
// can only catch up from that snapshot, which was taken before they were members.
func TestZeroSnapshotTransferAfterNewNodeJoins(t *testing.T) {
	conf := dgraphtest.NewClusterConfig().WithNumAlphas(1).WithNumZeros(3).
		WithReplicas(1).WithSnapshotConfig(11, time.Second)
	c, err := dgraphtest.NewLocalCluster(conf)
	require.NoError(t, err)
	defer func() { c.Cleanup(t.Failed()) }()

	// start one zero and one alpha
	require.NoError(t, c.StartZero(0))
	require.NoError(t, c.HealthCheck(true))
	require.NoError(t, c.StartAlpha(0))
	require.NoError(t, c.HealthCheck(false))

	gc, cleanup, err := c.Client()
	require.NoError(t, err)
	defer cleanup()
	require.NoError(t, gc.SetupSchema(`name: string @index(exact) .`))

	// Zero takes a snapshot on a one-minute tick, once the alpha has reported a checkpoint and
	// there are commits below it. Keep committing until the snapshot shows up in Zero's log.
	written := 0
	require.Eventually(t, func() bool {
		for range 5 {
			rdf := fmt.Sprintf("_:a <name> \"name%d\" .", written)
			if _, err := gc.Mutate(&api.Mutation{SetNquads: []byte(rdf), CommitNow: true}); err != nil {
				t.Logf("mutation %d: %v", written, err)
				return false
			}
			written++
		}
		found, err := c.ZeroLogContains(0, "CreateSnapshot i=")
		return err == nil && found
	}, 4*time.Minute, time.Second, "zero never took a snapshot")

	require.NoError(t, c.StartZero(1))
	require.NoError(t, c.StartZero(2))

	// Wait for the other zero nodes to receive the snapshot from the leader zero. Each one
	// serves /state through a linearizable read, so it answers only once it has caught up.
	for _, id := range []int{1, 2} {
		require.Eventually(t, func() bool {
			state, err := c.GetZeroState(id)
			return err == nil && len(state.Zeros) == 3
		}, time.Minute, time.Second, "zero%d did not catch up after joining", id)
	}
}
