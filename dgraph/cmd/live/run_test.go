/*
 * SPDX-FileCopyrightText: © 2017-2026 Istari Digital, Inc.
 * SPDX-License-Identifier: Apache-2.0
 */

package live

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"net"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	"github.com/dgraph-io/dgo/v250"
	"github.com/dgraph-io/dgo/v250/protos/api"
	"github.com/dgraph-io/dgraph/v25/chunker"
)

// The consumer goroutine of processLoadFile reads these, so they are set once for all tests.
func init() {
	opt.batchSize = 10
	opt.bufferSize = 10
}

func rdfLines(n int) string {
	var sb strings.Builder
	for i := range n {
		fmt.Fprintf(&sb, "_:n%d <name> \"v%d\" .\n", i, i)
	}
	return sb.String()
}

type countingChunker struct {
	chunker.Chunker
	chunks int
}

func (c *countingChunker) Chunk(r *bufio.Reader) (*bytes.Buffer, error) {
	c.chunks++
	return c.Chunker.Chunk(r)
}

// runLoadFile runs processLoadFile in the background and fails the test if it does not return.
func runLoadFile(t *testing.T, ctx context.Context, l *loader, ck chunker.Chunker, input string) error {
	t.Helper()
	rd := bufio.NewReader(strings.NewReader(input))
	done := make(chan error, 1)
	go func() { done <- l.processLoadFile(ctx, rd, ck) }()
	select {
	case err := <-done:
		return err
	case <-time.After(30 * time.Second):
		t.Fatal("processLoadFile did not return")
		return nil
	}
}

// The consumer fails on the first batch because namespace 7 does not exist.
func TestProcessLoadFileConsumerError(t *testing.T) {
	opt.namespaceToLoad = 7
	defer func() { opt.namespaceToLoad = 0 }()

	tests := []struct {
		name  string
		input string
	}{
		{"all batches fit in the channel", rdfLines(50)},
		{"parser blocked on a full channel", rdfLines(5000)},
		{"error seen between chunks", rdfLines(150000)},
		{"parse error after the consumer failed", rdfLines(5000) + "not an N-Quad\n"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				l := &loader{namespaces: map[uint64]struct{}{0: {}}, reqs: make(chan *request, 1000)}
				ck := &countingChunker{Chunker: chunker.NewChunker(chunker.RdfFormat, opt.batchSize)}
				err := runLoadFile(t, context.Background(), l, ck, tc.input)
				require.ErrorContains(t, err, "namespace doesn't exist")
				require.Equal(t, 1, ck.chunks)
			})
		})
	}
}

func TestProcessLoadFileCancelled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		l := &loader{namespaces: map[uint64]struct{}{0: {}}, reqs: make(chan *request, 1000)}
		ck := chunker.NewChunker(chunker.RdfFormat, opt.batchSize)
		require.ErrorIs(t, runLoadFile(t, ctx, l, ck, rdfLines(50)), context.Canceled)
	})
}

type mapAllocator struct {
	mu   sync.Mutex
	uids map[string]uint64
}

func (m *mapAllocator) AssignUid(string) (uint64, bool) { panic("not used in upsert mode") }
func (m *mapAllocator) BumpTo(uint64)                   {}
func (m *mapAllocator) Flush() error                    { return nil }

func (m *mapAllocator) CheckUid(xid string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.uids[xid] != 0
}

func (m *mapAllocator) SetUid(xid string, uid uint64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.uids[xid] = uid
}

// unavailableAlpha fails every query with Unavailable.
type unavailableAlpha struct {
	api.UnimplementedDgraphServer
}

func (unavailableAlpha) CheckVersion(context.Context, *api.Check) (*api.Version, error) {
	return &api.Version{Tag: "v25.0.0"}, nil
}

func (unavailableAlpha) Query(context.Context, *api.Request) (*api.Response, error) {
	return nil, status.Error(codes.Unavailable, "alpha is restarting")
}

func TestProcessLoadFileUpsertError(t *testing.T) {
	opt.upsertPredicate = "xid"
	defer func() { opt.upsertPredicate = "" }()

	lis := bufconn.Listen(1 << 20)
	srv := grpc.NewServer()
	api.RegisterDgraphServer(srv, unavailableAlpha{})
	go func() { _ = srv.Serve(lis) }()
	defer srv.Stop()

	dc, err := dgo.NewClient("passthrough:///bufnet",
		dgo.WithGrpcOption(grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return lis.DialContext(ctx)
		})),
		dgo.WithGrpcOption(grpc.WithTransportCredentials(insecure.NewCredentials())))
	require.NoError(t, err)
	defer dc.Close()

	l := &loader{
		opts:       batchMutationOptions{Ctx: context.Background()},
		dc:         dc,
		alloc:      &mapAllocator{uids: map[string]uint64{}},
		reqs:       make(chan *request, 1000),
		namespaces: map[uint64]struct{}{0: {}},
	}
	ck := chunker.NewChunker(chunker.RdfFormat, opt.batchSize)
	err = runLoadFile(t, context.Background(), l, ck, rdfLines(50))
	require.Equal(t, codes.Unavailable, status.Code(err), "got %v", err)
	require.ErrorContains(t, err, "alpha is restarting")
}
