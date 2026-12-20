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

type snapshotRequestCapture struct {
	pb.UnimplementedWorkerServer
	requests chan *pb.Snapshot
}

func (s *snapshotRequestCapture) StreamSnapshot(stream pb.Worker_StreamSnapshotServer) error {
	request, err := stream.Recv()
	if err != nil {
		return err
	}
	s.requests <- request
	return errors.New("stop after snapshot request")
}

func TestPopulateSnapshotPreservesLeaderContext(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)

	server := grpc.NewServer()
	capture := &snapshotRequestCapture{requests: make(chan *pb.Snapshot, 1)}
	pb.RegisterWorkerServer(server, capture)
	go func() {
		_ = server.Serve(listener)
	}()
	t.Cleanup(server.Stop)

	previousStore := pstore
	db, err := badger.OpenManaged(badger.DefaultOptions(t.TempDir()).WithLogger(nil))
	require.NoError(t, err)
	pstore = db
	t.Cleanup(func() {
		pstore = previousStore
		require.NoError(t, db.Close())
	})

	addr := listener.Addr().String()
	pool := conn.GetPools().Connect(addr, nil)
	require.NotNil(t, pool)
	t.Cleanup(func() {
		conn.GetPools().Remove(addr)
	})

	leader := &pb.RaftContext{Id: 1, Addr: "leader:7080", Group: 1}
	follower := &pb.RaftContext{Id: 2, Addr: "follower:7080", Group: 1}
	n := &node{
		Node: &conn.Node{RaftContext: follower},
		ctx:  context.Background(),
	}
	snap := &pb.Snapshot{Context: leader, ReadTs: 10, SinceTs: 1}

	err = n.populateSnapshot(snap, pool)
	require.ErrorContains(t, err, "stop after snapshot request")
	require.Same(t, leader, snap.Context, "snapshot retries must keep the leader address")

	request := <-capture.requests
	require.Equal(t, follower.GetId(), request.Context.GetId())
	require.Equal(t, follower.GetAddr(), request.Context.GetAddr())
}
