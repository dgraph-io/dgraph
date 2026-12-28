//go:build gql_experiment

/*
 * SPDX-License-Identifier: Apache-2.0
 */

package ferry

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dgraph-io/dgraph/v25/edgraph"
	"github.com/dgraph-io/dgraph/v25/gql"
)

// checkFerryCancellation tests when a clerk abandons a print request.
// Cancel at each stage of the actual handler and wait for it to return.
// Both admission slots must be available again within one second.
func checkFerryCancellation(t *testing.T, s *ferrySnapshot, token string) time.Duration {
	return checkReadCancellation(t, s, token, deskQuery)
}

func checkReadCancellation(t *testing.T, s *ferrySnapshot, token, query string) time.Duration {
	t.Helper()
	// The fifth lookup starts the target filter after the root and link.
	const cancelAt int64 = 5
	var worst time.Duration
	for _, stage := range []string{"admission", "upload", "parse", "execution", "encode"} {
		snapshot := *s
		if stage == "admission" {
			s.slot <- struct{}{}
		}
		var during, tasks atomic.Int64
		finished := make(chan time.Duration, 1)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx, cancel := context.WithCancel(r.Context())
			defer cancel()
			var canceled time.Time
			snapshot.testStage = func(point string) {
				if stage == point {
					during.Store(edgraph.GQLPendingQueries())
					canceled = time.Now()
					cancel()
				}
			}
			ctx = gql.ObserveTasks(ctx, func(context.Context) {
				if tasks.Add(1) == cancelAt {
					snapshot.testStage("execution")
				}
			})
			snapshot.ServeHTTP(w, r.WithContext(ctx))
			finished <- time.Since(canceled)
		}))
		t.Cleanup(server.Close)
		postFerry(t, token, query, 408, func(r *http.Request) {
			r.URL.Host = strings.TrimPrefix(server.URL, "http://")
		})
		elapsed := <-finished
		server.Close()
		worst = max(worst, elapsed)
		require.Less(t, elapsed, time.Second, stage)
		if stage == "admission" {
			<-s.slot
		}
		if stage == "execution" {
			require.Positive(t, during.Load())
			require.Equal(t, cancelAt, tasks.Load())
		}
		if stage == "encode" {
			require.Greater(t, tasks.Load(), int64(2))
		}
		require.Empty(t, s.slot)
		require.Zero(t, edgraph.GQLPendingQueries())
	}
	t.Logf("Cancellation to handler return across five stages, maximum %s", worst)
	return worst
}

// checkStalledUpload tests a desk that stops sending a statement mid-word.
// The connection must time out and free the slot for another clerk.
func checkStalledUpload(t *testing.T, s *ferrySnapshot, token string) {
	t.Helper()
	c, err := net.DialTimeout("tcp", "127.0.0.1:8080", time.Second)
	require.NoError(t, err)
	defer c.Close()
	require.NoError(t, c.SetDeadline(time.Now().Add(7*time.Second)))
	start := time.Now()
	_, err = fmt.Fprintf(c, "POST /gql HTTP/1.1\r\nHost: localhost\r\nContent-Type: text/plain\r\n"+
		"X-Dgraph-AccessToken: %s\r\nContent-Length: 60\r\n\r\nMA", token)
	require.NoError(t, err)
	require.Eventually(t, func() bool { return len(s.slot) == 1 }, time.Second, 5*time.Millisecond)
	resp, err := http.ReadResponse(bufio.NewReader(c), nil)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, 408, resp.StatusCode)
	require.Empty(t, s.slot)
	elapsed := time.Since(start)
	require.Less(t, elapsed, 6*time.Second)
	t.Logf("Stalled upload responded and released slot in %s", elapsed)
}

// A pipe gives the handler the same deadline and blocking I/O semantics as
// a socket. Nobody reads the response or finishes the partial request.
type stalledPeer struct {
	net.Conn
	*httptest.ResponseRecorder
	waiting chan struct{}
}

func (p *stalledPeer) Write(b []byte) (int, error) {
	close(p.waiting)
	return p.Conn.Write(b)
}

// checkBlockedIO tests a clerk closing the page mid-upload or mid-response.
// Neither blocked operation may keep the handler or a query slot alive for a second.
func checkBlockedIO(t *testing.T, s *ferrySnapshot, token string) {
	t.Helper()
	for _, upload := range []bool{true, false} {
		server, client := net.Pipe()
		defer server.Close()
		defer client.Close()
		peer := &stalledPeer{server, httptest.NewRecorder(), make(chan struct{})}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		req := httptest.NewRequestWithContext(ctx, "POST", "/gql", strings.NewReader(deskQuery))
		req.Header.Set("Content-Type", "text/plain")
		req.Header.Set("X-Dgraph-AccessToken", token)
		if upload {
			req.Body = server
		}
		done := make(chan struct{})
		go func() {
			defer close(done)
			s.ServeHTTP(peer, req)
		}()
		if upload {
			require.NoError(t, client.SetWriteDeadline(time.Now().Add(time.Second)))
			_, err := client.Write([]byte("MA"))
			require.NoError(t, err)
		} else {
			select {
			case <-peer.waiting:
			case <-time.After(time.Second):
				t.Fatal("response did not start")
			}
		}
		start := time.Now()
		cancel()
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatal("blocked I/O outlived cancellation")
		}
		require.Empty(t, s.slot)
		require.Zero(t, edgraph.GQLPendingQueries())
		if upload {
			require.Equal(t, 408, peer.Code)
		} else {
			require.Equal(t, 200, peer.Code)
		}
		t.Logf("Blocked I/O (upload %v) released in %s", upload, time.Since(start))
	}
}
