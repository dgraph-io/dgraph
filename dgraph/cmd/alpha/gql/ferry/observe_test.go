//go:build gql_experiment

/*
 * SPDX-License-Identifier: Apache-2.0
 */

package ferry

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/golang/glog"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/dgraph-io/dgraph/v25/audit"
)

// checkFerryRequests tests the public request boundary. A clerk should get
// actionable diagnostics without sending invalid statements to storage or
// leaving the booking details in server diagnostics.
func checkFerryRequests(t *testing.T, desk, limited string, ids map[string]string, tasks *atomic.Int64) {
	t.Helper()
	checkDiagnostics := watchFerryDiagnostics(t)
	const renamed = "MATCH (guest:Passenger)-[:BOOKED]->(trip:Sailing) RETURN trip"
	var table ferryTable
	require.NoError(t, json.Unmarshal(postFerry(t, desk, renamed, 200), &table))
	require.Equal(t, []string{"trip"}, table.Columns)
	require.ElementsMatch(t, [][1]string{{ids["F1"]}, {ids["F2"]}, {ids["F2"]}}, table.Rows)
	full := deskQuery + strings.Repeat(" ", ferryBytes-len(deskQuery))
	postFerry(t, desk, full, 200)
	start := tasks.Load()
	require.Positive(t, start)
	for _, invalid := range []struct {
		input, category string
		line, col       int
	}{
		{"MATCH (p:Passenger\n-[:BOOKED]->(s:Sailing) RETURN s", "syntax", 2, 1},
		{strings.TrimSuffix(deskQuery, "s") + "trip", "unbound", 1, len(deskQuery)},
		{strings.TrimSuffix(deskQuery, "s") + "DISTINCT s", "unsupported", 1, len(deskQuery)},
		{"INSERT AuditStatementMarker", "unsupported", 1, 1},
	} {
		var problem ferryError
		require.NoError(t, json.Unmarshal(postFerry(t, desk, invalid.input, 400), &problem))
		require.Equal(t, ferryError{invalid.category, invalid.line, invalid.col}, problem)
	}
	postFerry(t, desk, full+"x", 413)
	postFerry(t, desk, full+"x", 413, func(r *http.Request) { r.ContentLength = -1 })
	postFerry(t, desk, deskQuery, 400, func(r *http.Request) { r.URL.RawQuery = "graph=AuditURLMarker" })
	postFerry(t, desk, deskQuery, 400, func(r *http.Request) { r.Method = "GET" })
	for _, field := range []string{
		"Content-Encoding", "X-Dgraph-Namespace", "X-Dgraph-StartTs", "X-Dgraph-Hash", "Authorization",
	} {
		postFerry(t, desk, deskQuery, 400, func(r *http.Request) { r.Header.Set(field, "AuditHeaderMarker") })
	}
	postFerry(t, desk, deskQuery, 403, func(r *http.Request) { r.Header.Add("X-Dgraph-AccessToken", desk) })
	for _, jwt := range []string{"", "AuditCredentialMarker", limited} {
		postFerry(t, jwt, deskQuery, 403)
	}
	require.Equal(t, start, tasks.Load(), "unexpected graph work")

	checkDiagnostics(desk, limited, deskQuery, renamed, "AuditStatementMarker", "AuditURLMarker",
		"AuditHeaderMarker", "AuditCredentialMarker", "passengers(func:", ids["F1"], ids["F2"], ids["Jo"], ids["Sam"])
}

// Capture the application requests only. Setup uses a different identity.
func watchFerryDiagnostics(t *testing.T) func(...string) {
	t.Helper()
	recorder := tracetest.NewSpanRecorder()
	provider := trace.NewTracerProvider(trace.WithSpanProcessor(recorder))
	otel.SetTracerProvider(provider)
	t.Cleanup(func() { require.NoError(t, provider.Shutdown(context.Background())) })
	glog.Flush()
	logs, err := glog.Names("INFO")
	require.NoError(t, err)
	require.NotEmpty(t, logs)
	log, err := os.Open(logs[0])
	require.NoError(t, err)
	t.Cleanup(func() { _ = log.Close() })
	_, err = log.Seek(0, io.SeekEnd)
	require.NoError(t, err)

	return func(markers ...string) {
		t.Helper()
		defer func() { require.NoError(t, provider.Shutdown(t.Context())) }()
		var observed bytes.Buffer
		glog.Flush()
		_, err = io.Copy(&observed, log)
		require.NoError(t, err)
		resp, err := http.Get("http://127.0.0.1:8080/debug/prometheus_metrics")
		require.NoError(t, err)
		defer resp.Body.Close()
		require.Equal(t, 200, resp.StatusCode)
		n, err := io.Copy(&observed, resp.Body)
		require.NoError(t, err)
		require.Positive(t, n)
		spans := recorder.Ended()
		require.NotEmpty(t, spans)
		queries := 0
		for _, span := range spans {
			if span.Name() == "Server.Query" {
				queries++
			}
			fmt.Fprint(&observed, span.Name(), span.Attributes(), span.Events(), span.Status())
		}
		require.GreaterOrEqual(t, queries, 2)
		for i, marker := range markers {
			require.False(t, bytes.Contains(observed.Bytes(), []byte(marker)), "diagnostic marker %d", i)
		}
		t.Logf("Checked logs, %d completed spans and %d bytes of metrics for request markers", len(spans), n)
	}
}

type ferryEvent struct {
	User, Status string
	Namespace    uint64
}

type ferryAuditRecord struct {
	Endpoint, User, Status string
	Namespace              *uint64
	Body                   string `json:"req_body"`
	Query                  any    `json:"query_param"`
}

func (e ferryAuditRecord) attributedAndRedacted() bool {
	return e.Namespace != nil && e.Body == "" && e.Query == nil
}

// TestFerryAttribution tests the clerk's audit trail across log rotation.
// The operator needs to know which company printed a ticket. Accept an explicit
// zero, reject a missing company or private details and count both files.
func TestFerryAttribution(t *testing.T) {
	for _, raw := range []string{`{}`, `{"namespace":null}`, `{"namespace":0,"req_body":"secret"}`,
		`{"namespace":0,"query_param":{"ticket":"secret"}}`} {
		var e ferryAuditRecord
		require.NoError(t, json.Unmarshal([]byte(raw), &e))
		require.False(t, e.attributedAndRedacted())
	}
	t.Chdir(t.TempDir())
	require.NoError(t, os.Mkdir("audit", 0700))
	for n, suffix := range []string{"1", "1-2026-12-27T01-00-00.000"} {
		data := fmt.Sprintf(`{"endpoint":"/gql","namespace":%d,"user":"desk","status":"OK"}`, n)
		require.NoError(t, os.WriteFile("audit/alpha_audit_"+suffix+".log", []byte(data), 0600))
	}
	require.ElementsMatch(t, []ferryEvent{{"desk", "OK", 0}, {"desk", "OK", 1}}, ferryEvents(t))
}

func ferryEvents(t *testing.T) []ferryEvent {
	t.Helper()
	files, err := filepath.Glob("audit/alpha_audit_*.log")
	require.NoError(t, err)
	require.NotEmpty(t, files)
	var events []ferryEvent
	for _, path := range files {
		events = append(events, readFerryEvents(t, path)...)
	}
	return events
}

func readFerryEvents(t *testing.T, path string) []ferryEvent {
	t.Helper()
	file, err := os.Open(path)
	require.NoError(t, err)
	defer file.Close()
	d := json.NewDecoder(file)
	var events []ferryEvent
	for d.More() {
		var e ferryAuditRecord
		require.NoError(t, d.Decode(&e))
		if e.Endpoint != "/gql" {
			continue
		}
		require.True(t, e.attributedAndRedacted())
		events = append(events, ferryEvent{e.User, e.Status, *e.Namespace})
	}
	return events
}

// checkFerryAudit tests the flushed log. An operator must be able to tell a
// successful print from a refusal without storing any request or ticket data.
func checkFerryAudit(t *testing.T, other uint64) {
	t.Helper()
	found := make(map[string]int)
	foreign := 0
	for _, e := range ferryEvents(t) {
		if e.User == audit.UnknownUser {
			require.Equal(t, uint64(audit.UnknownNamespace), e.Namespace)
		} else if e.Namespace != 0 {
			if e.User == "desk" && e.Status == "Forbidden" {
				require.Equal(t, other, e.Namespace)
				foreign++
			}
			continue
		}
		found[e.User+" "+e.Status]++
	}
	require.Equal(t, 1, foreign)
	require.Equal(t, 3, found[audit.UnknownUser+" Forbidden"])
	for _, want := range []string{"desk OK", "desk Bad Request", "visitor Forbidden", audit.UnknownUser + " Forbidden"} {
		require.Positive(t, found[want], want)
	}
}
