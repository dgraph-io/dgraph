/*
 * SPDX-FileCopyrightText: © 2017-2026 Istari Digital, Inc.
 * SPDX-License-Identifier: Apache-2.0
 */

package x

import (
	"bufio"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/dgraph-io/ristretto/v2/z"
	"github.com/stretchr/testify/require"
)

func TestTLSBaseConfigRefusesRSAKeyExchange(t *testing.T) {
	ts := httptest.NewUnstartedServer(nil)
	ts.TLS = TLSBaseConfig()
	ts.StartTLS()
	t.Cleanup(ts.Close)

	dial := func(suite uint16) error {
		conn, err := tls.Dial("tcp", ts.Listener.Addr().String(), &tls.Config{
			InsecureSkipVerify: true,
			MaxVersion:         tls.VersionTLS12,
			CipherSuites:       []uint16{suite},
		})
		if err == nil {
			conn.Close()
		}
		return err
	}
	require.NoError(t, dial(tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256))
	require.Error(t, dial(tls.TLS_RSA_WITH_AES_128_GCM_SHA256))
	require.Error(t, dial(tls.TLS_RSA_WITH_AES_256_GCM_SHA384))
	require.Error(t, dial(tls.TLS_RSA_WITH_AES_256_CBC_SHA))
}

func TestPlaintextServesOnlyHealthUnderTLS(t *testing.T) {
	ts := httptest.NewTLSServer(nil)
	tlsCfg := &tls.Config{Certificates: ts.TLS.Certificates}
	ts.Close()

	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "OK") })
	mux.HandleFunc("/secret", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "secret") })

	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { l.Close() })
	go StartListenHttpAndHttps(l, tlsCfg, z.NewCloser(1), mux)

	do := func(conn net.Conn, r *bufio.Reader, path string) (int, string) {
		_, err := fmt.Fprintf(conn, "GET %s HTTP/1.1\r\nHost: x\r\n\r\n", path)
		require.NoError(t, err)
		resp, err := http.ReadResponse(r, nil)
		require.NoError(t, err)
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		return resp.StatusCode, string(body)
	}
	dial := func() (net.Conn, *bufio.Reader) {
		conn, err := net.Dial("tcp", l.Addr().String())
		require.NoError(t, err)
		t.Cleanup(func() { conn.Close() })
		return conn, bufio.NewReader(conn)
	}

	conn, r := dial()
	code, body := do(conn, r, "/health")
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, "OK", body)

	for _, first := range []string{"/health", "/healthz", "/health/../secret"} {
		conn, r := dial()
		do(conn, r, first)
		if _, err := fmt.Fprint(conn, "GET /secret HTTP/1.1\r\nHost: x\r\n\r\n"); err != nil {
			continue
		}
		resp, err := http.ReadResponse(r, nil)
		if err != nil {
			continue
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		require.NotEqual(t, http.StatusOK, resp.StatusCode, first)
		require.NotContains(t, string(body), "secret", first)
	}
}
