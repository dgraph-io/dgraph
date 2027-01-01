/*
 * SPDX-FileCopyrightText: © 2017-2026 Istari Digital, Inc.
 * SPDX-License-Identifier: Apache-2.0
 */

package zero

import (
	"context"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dgraph-io/dgraph/v25/protos/pb"
)

func newRemoveNodeTestServer() *Server {
	return &Server{state: &pb.MembershipState{Groups: map[uint32]*pb.Group{
		1: {
			Members: map[uint64]*pb.Member{1: {Id: 1, GroupId: 1}},
			Tablets: map[string]*pb.Tablet{"name": {Predicate: "name", GroupId: 1}},
		},
	}}}
}

func TestRemoveNodeValidation(t *testing.T) {
	s := newRemoveNodeTestServer()
	ctx := context.Background()

	_, err := s.RemoveNode(ctx, &pb.RemoveNodeRequest{NodeId: 1, GroupId: 2})
	require.ErrorContains(t, err, "No group with groupId 2 found")

	_, err = s.RemoveNode(ctx, &pb.RemoveNodeRequest{NodeId: 2, GroupId: 1})
	require.ErrorContains(t, err, "No node with nodeId 2 found in group 1")

	_, err = s.RemoveNode(ctx, &pb.RemoveNodeRequest{NodeId: 1, GroupId: 1})
	require.ErrorContains(t, err, "Move all tablets from group 1 before removing the last node")
}

// RemoveNode must read s.state under the read lock, because applying Raft
// proposals changes it under the write lock. Run with -race.
func TestRemoveNodeConcurrentWithStateChange(t *testing.T) {
	s := newRemoveNodeTestServer()
	ctx := context.Background()

	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-done:
				return
			default:
			}
			s.Lock()
			s.state.Groups[2] = &pb.Group{}
			delete(s.state.Groups, 2)
			s.Unlock()
		}
	}()

	for range 1000 {
		_, err := s.RemoveNode(ctx, &pb.RemoveNodeRequest{NodeId: 1, GroupId: 1})
		require.ErrorContains(t, err, "Move all tablets")
	}
	close(done)
	wg.Wait()
}
