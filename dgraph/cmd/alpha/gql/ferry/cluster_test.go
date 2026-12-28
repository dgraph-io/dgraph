//go:build gql_experiment || gql_clients

/*
 * SPDX-License-Identifier: Apache-2.0
 */

package ferry

import (
	"crypto/rand"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dgraph-io/dgraph/v25/dgraph/cmd"
	"github.com/dgraph-io/dgraph/v25/x"
)

// TestFerryClients tests existing clients with no GQL route mounted.
// A harbor operator should see authorized updates to the beacon while
// a visitor cannot change its name through either existing interface.
func TestFerryClients(t *testing.T) {
	runFerryCluster(t, func(_, _ func()) func() {
		checkFerryClients(t)
		return nil
	})
}

// Run each test alone in a fresh network namespace. Inspect the audit
// file only once Alpha has flushed it and stopped.
func runFerryCluster(t *testing.T, checks func(stop, start func()) func()) {
	t.Helper()
	if os.Getenv("DGRAPH_GQL_ISOLATED") != "1" {
		t.Skip("requires a disposable networkless container")
	}
	addrs, err := net.InterfaceAddrs()
	require.NoError(t, err)
	for _, addr := range addrs {
		ip, _, err := net.ParseCIDR(addr.String())
		require.NoError(t, err)
		require.True(t, ip.IsLoopback(), "only loopback may be reachable")
	}
	for _, port := range []string{"5080", "6080", "7080", "8080", "9080"} {
		l, err := net.Listen("tcp", "127.0.0.1:"+port)
		require.NoError(t, err)
		require.NoError(t, l.Close())
	}
	zeroDir := t.TempDir()
	alphaDir := t.TempDir()
	t.Chdir(alphaDir)
	secret := filepath.Join(alphaDir, "secret")
	require.NoError(t, os.WriteFile(secret, []byte(rand.Text()+rand.Text()), 0600))
	var zero *exec.Cmd
	stop := func() {
		if zero != nil {
			require.NoError(t, zero.Process.Kill())
			_ = zero.Wait()
			zero = nil
		}
	}
	start := func() {
		zero = exec.CommandContext(t.Context(), "dgraph", "zero", "--bindall=false",
			"--my=127.0.0.1:5080", "--replicas=1", "--telemetry=reports=false")
		zero.Dir = zeroDir
		require.NoError(t, zero.Start())
	}
	start()
	defer stop()

	cmd.RootCmd.SetArgs([]string{"alpha", "--bindall=false", "--my=127.0.0.1:7080",
		"--zero=127.0.0.1:5080", "--acl=secret-file=" + secret, "--cache=size-mb=256",
		"--audit=output=" + filepath.Join(alphaDir, "audit"), "--telemetry=reports=false"})
	var afterShutdown func()
	done := make(chan struct{})
	go func() { defer close(done); cmd.Execute() }()
	defer func() {
		x.ServerCloser.Signal()
		select {
		case <-done:
			if !t.Failed() && afterShutdown != nil {
				afterShutdown()
			}
		case <-time.After(30 * time.Second):
			t.Error("Alpha shutdown timed out")
		}
	}()
	afterShutdown = checks(stop, start)
}
