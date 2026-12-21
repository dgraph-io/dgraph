/*
 * SPDX-FileCopyrightText: © 2017-2026 Istari Digital, Inc.
 * SPDX-License-Identifier: Apache-2.0
 */

package x

import (
	"io"
	"net/http"
	"net/http/httptest"
	_ "net/http/pprof"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSanitizedDefaultServeMuxHidesCmdline(t *testing.T) {
	const secret = "token=s3cr3t"
	args := os.Args
	os.Args = append([]string{args[0]}, "--security", secret)
	t.Cleanup(func() { os.Args = args })

	srv := httptest.NewServer(SanitizedDefaultServeMux())
	t.Cleanup(srv.Close)
	get := func(path string) (int, string) {
		resp, err := http.Get(srv.URL + path)
		require.NoError(t, err)
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		return resp.StatusCode, string(body)
	}

	code, _ := get("/debug/pprof/cmdline")
	require.Equal(t, http.StatusNotFound, code)
	code, _ = get("/debug/pprof/heap")
	require.Equal(t, http.StatusOK, code)

	for _, path := range []string{
		"/debug/pprof/cmdline", "/debug/pprof/cmdline/", "//debug/pprof/cmdline",
		"/debug/pprof//cmdline", "/debug/pprof/%63mdline",
		"/debug/vars", "/debug/vars/", "//debug/vars", "/debug/%76ars",
	} {
		_, body := get(path)
		require.NotContains(t, body, secret, path)
	}
}
