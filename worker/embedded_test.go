/*
 * SPDX-FileCopyrightText: © 2017-2026 Istari Digital, Inc.
 * SPDX-License-Identifier: Apache-2.0
 */

package worker

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dgraph-io/dgraph/v25/posting"
	"github.com/dgraph-io/dgraph/v25/protos/pb"
)

func TestEmbeddedInitResetsOracle(t *testing.T) {
	oldNode, oldStore, oldTs := gr.Node, pstore, posting.Oracle().MaxAssigned()
	defer func() {
		gr.Node, pstore = oldNode, oldStore
		posting.Oracle().ProcessDelta(&pb.OracleDelta{MaxAssigned: oldTs})
	}()

	posting.Oracle().ProcessDelta(&pb.OracleDelta{MaxAssigned: oldTs + 100})
	InitForLite(nil)
	require.Zero(t, posting.Oracle().MaxAssigned())
}

// Embedded mode has no timestamp source for rollups and nothing to stop them. A rollup started
// after indexing would block forever, and so would the next index build that waits for it.
func TestEmbeddedNodeDoesNotStartRollups(t *testing.T) {
	oldNode, oldStore := gr.Node, pstore
	defer func() { gr.Node, pstore = oldNode, oldStore }()

	// A running rollup stops the fake clock, so a real timer has to end the test.
	watchdog := time.AfterFunc(10*time.Second, func() {
		panic("embedded mode started a rollup after indexing")
	})
	defer watchdog.Stop()

	synctest.Test(t, func(t *testing.T) {
		InitForLite(nil)
		n := groups().Node
		closer, err := n.startTask(opIndexing)
		require.NoError(t, err)
		require.True(t, n.isRunningTask(opIndexing))

		closer.Done()
		time.Sleep(11 * time.Second)
		require.Empty(t, GetOngoingTasks())
	})
}
