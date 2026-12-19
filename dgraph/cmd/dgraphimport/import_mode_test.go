//go:build integration2

/*
 * SPDX-FileCopyrightText: © 2017-2026 Istari Digital, Inc.
 * SPDX-License-Identifier: Apache-2.0
 */
package dgraphimport

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/dgraph-io/dgo/v250/protos/api"
	"github.com/dgraph-io/dgraph/v25/dgraphtest"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/metadata"
)

// TestRejectedStreamKeepsImportMode starts an import, then opens a stream with no token. The
// rejected call must leave the Alpha in import mode.
func TestRejectedStreamKeepsImportMode(t *testing.T) {
	const token = "super-secret-admin-token"
	conf := dgraphtest.NewClusterConfig().WithNumAlphas(1).WithNumZeros(1).WithReplicas(1).
		WithSecurityToken(token)
	c, err := dgraphtest.NewLocalCluster(conf)
	require.NoError(t, err)
	defer func() { c.Cleanup(t.Failed()) }()
	require.NoError(t, c.Start())

	gc, cleanup, err := c.Client()
	require.NoError(t, err)
	defer cleanup()
	require.NoError(t, waitForClusterReady(t, c, gc, 60*time.Second))

	url, err := c.GetAlphaGrpcEndpoint(0)
	require.NoError(t, err)
	dc, err := newClient(fmt.Sprintf("dgraph://%s", url))
	require.NoError(t, err)

	admin := metadata.AppendToOutgoingContext(context.Background(), "auth-token", token)
	_, err = dc.UpdateExtSnapshotStreamingState(admin,
		&api.UpdateExtSnapshotStreamingStateRequest{Start: true})
	require.NoError(t, err)
	_, err = gc.Query("schema{}")
	require.ErrorContains(t, err, "the server is in draining mode")

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := dc.StreamExtSnapshot(ctx)
	require.NoError(t, err)
	_ = out.Send(&api.StreamExtSnapshotRequest{GroupId: 1})
	_, err = out.Recv()
	require.ErrorContains(t, err, "No Auth Token found")

	_, err = gc.Query("schema{}")
	require.ErrorContains(t, err, "the server is in draining mode")

	_, err = dc.UpdateExtSnapshotStreamingState(admin,
		&api.UpdateExtSnapshotStreamingStateRequest{Finish: true, DropData: true})
	require.NoError(t, err)
	require.NoError(t, validateClientConnection(t, gc, 60*time.Second))
	_, err = gc.Query("schema{}")
	require.NoError(t, err)
}
