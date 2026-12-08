/*
 * SPDX-FileCopyrightText: © 2017-2026 Istari Digital, Inc.
 * SPDX-License-Identifier: Apache-2.0
 */

package worker

import (
	"context"
	"errors"
	"net"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"

	"github.com/dgraph-io/badger/v4"
	"github.com/dgraph-io/dgraph/v25/conn"
	"github.com/dgraph-io/dgraph/v25/protos/pb"
)

type failingSnapshotServer struct {
	pb.UnimplementedWorkerServer
}

func (failingSnapshotServer) StreamSnapshot(pb.Worker_StreamSnapshotServer) error {
	return errors.New("simulated StreamSnapshot failure")
}

// A failed StreamSnapshot attempt must not rewrite the snapshot's Context, because the caller
// retries with the same *pb.Snapshot and picks the peer to fetch from out of snap.Context.Addr.
func TestPopulateSnapshotKeepsLeaderContext(t *testing.T) {
	ps, err := badger.OpenManaged(badger.DefaultOptions(t.TempDir()))
	require.NoError(t, err)
	defer func() { require.NoError(t, ps.Close()) }()
	old := pstore
	pstore = ps
	defer func() { pstore = old }()

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	srv := grpc.NewServer()
	pb.RegisterWorkerServer(srv, failingSnapshotServer{})
	go func() { _ = srv.Serve(lis) }()
	defer srv.Stop()

	pool := conn.GetPools().Connect(lis.Addr().String(), nil)
	require.NotNil(t, pool)
	defer conn.GetPools().Remove(lis.Addr().String())

	self := &pb.RaftContext{Id: 2, Group: 1, Addr: "follower:7080"}
	n := &node{Node: &conn.Node{RaftContext: self}, ctx: context.Background()}

	leader := &pb.RaftContext{Id: 1, Group: 1, Addr: "leader:7080"}
	snap := &pb.Snapshot{Context: leader, Index: 10, ReadTs: 20}

	require.Error(t, n.populateSnapshot(snap, pool))
	require.Equal(t, "leader:7080", snap.Context.GetAddr(),
		"retry would target the follower itself instead of the leader")
}
