//go:build gql_experiment

/*
 * SPDX-License-Identifier: Apache-2.0
 */

package ferry

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"time"

	"github.com/golang/glog"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/dgraph-io/dgo/v250/protos/api"
	"github.com/dgraph-io/dgraph/v25/audit"
	"github.com/dgraph-io/dgraph/v25/edgraph"
	"github.com/dgraph-io/dgraph/v25/gql"
	"github.com/dgraph-io/dgraph/v25/protos/pb"
	"github.com/dgraph-io/dgraph/v25/schema"
	"github.com/dgraph-io/dgraph/v25/x"
)

const (
	ferryBytes   = 4096
	ferrySources = 1000
	ferryLinks   = 1000
	ferryRows    = 1000
	ferryTypes   = 4096
)

// Only the isolated test mounts a handler. Setup fixes the tenant,
// mapping, disclosure policy and verified snapshot for the whole run.
type ferrySnapshot struct {
	ns        uint64
	mapping   gql.Mapping
	disclose  map[string]bool
	slot      chan struct{}
	testStage func(string) // isolated cancellation and policy-change probes only

	ts       uint64
	hash     string
	manifest map[string][]string // every passenger, including those without bookings
}

func (s *ferrySnapshot) reserve(ctx context.Context) bool {
	select {
	case s.slot <- struct{}{}:
		return true
	case <-ctx.Done():
		return false
	}
}

func (s *ferrySnapshot) stage(name string) {
	if s.testStage != nil {
		s.testStage(name)
	}
}

type ferryTable struct {
	Columns []string    `json:"columns"`
	Rows    [][1]string `json:"rows"`
}

func ferrySchema(ctx context.Context, ns uint64, m gql.Mapping) bool {
	if m.Selection() == "" {
		return false
	}
	state := schema.State()
	labels, ok := state.Get(ctx, x.NamespaceAttr(ns, "dgraph.type"))
	links, found := state.Get(ctx, x.NamespaceAttr(ns, m.Predicate))
	return ok && found && !state.IndexingInProgress() &&
		labels.ValueType == pb.Posting_STRING && labels.List && !labels.Lang &&
		labels.Directive == pb.SchemaUpdate_INDEX && slices.Equal(labels.Tokenizer, []string{"exact"}) &&
		links.ValueType == pb.Posting_UID && links.List && !links.NoConflict && links.Directive == pb.SchemaUpdate_NONE
}

// Verify each parent with its own children before dropping the parent.
// Neither absent fields nor duplicate roots can stand in for a missing pair.
func (s *ferrySnapshot) project(ctx context.Context, data []byte, stmt ferryStatement) *ferryTable {
	var result struct {
		Passengers []struct {
			UID    string
			Booked []struct{ UID string }
		}
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if !json.Valid(data) || d.Decode(&result) != nil || result.Passengers == nil ||
		len(result.Passengers) != len(s.manifest) || len(result.Passengers) > ferrySources {
		return nil
	}
	table := &ferryTable{Columns: []string{stmt.target}, Rows: make([][1]string, 0)}
	seen := make(map[string]bool)
	for _, p := range result.Passengers {
		want, ok := s.manifest[p.UID]
		if !ok || seen[p.UID] || len(p.Booked) != len(want) || ctx.Err() != nil {
			return nil
		}
		seen[p.UID] = true
		var targets []string
		for _, child := range p.Booked {
			targets = append(targets, child.UID)
		}
		slices.Sort(targets)
		if !slices.Equal(targets, want) || len(table.Rows)+len(targets) > ferryRows {
			return nil
		}
		for _, id := range targets {
			table.Rows = append(table.Rows, [1]string{id})
		}
	}
	return table
}

func ferryIdentity(ctx context.Context, r *http.Request) (context.Context, string, uint64) {
	// Verbose identity diagnostics may include credential parsing errors.
	// This disposable deployment uses the normal Alpha identity prelude at V(0).
	if !bool(glog.V(2)) && len(r.Header.Values("X-Dgraph-AccessToken")) == 1 && x.WorkerConfig.AclEnabled &&
		x.AuthenticatorName() == edgraph.PresharedAuthenticator().Name() && !x.TenantResolverInstalled() {
		ctx = x.AttachRequestIdentity(x.ClearIncomingNamespace(ctx), r)
		p := x.PrincipalFrom(ctx)
		if p != nil && p.Method == x.MethodACL && p.Issuer == "dgraph-acl" && p.Subject != "" {
			resolved, err := x.ResolveTenant(ctx)
			ns, nsErr := x.ExtractNamespace(resolved)
			if err == nil && nsErr == nil && p.Claims["namespace"] == float64(ns) {
				return resolved, p.Subject, ns
			}
		}
	}
	return x.WithPrincipal(ctx, nil), audit.UnknownUser, audit.UnknownNamespace
}

func ferryHeaders(r *http.Request) bool {
	if r.Method != http.MethodPost || r.RequestURI != "/gql" || len(r.Trailer) != 0 ||
		len(r.Header.Values("Content-Type")) != 1 || r.Header.Get("Content-Type") != "text/plain" {
		return false
	}
	for key := range r.Header {
		switch key {
		case "Content-Type", "Content-Length", "X-Dgraph-Accesstoken", "User-Agent",
			"Accept", "Accept-Encoding", "Connection":
		default:
			return false
		}
	}
	return true
}

func (s *ferrySnapshot) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	end := start.Add(5 * time.Second)
	if t := x.Config.QueryTimeout; t > 0 && t < 5*time.Second {
		end = start.Add(t)
	}
	if earlier, ok := r.Context().Deadline(); ok && earlier.Before(end) {
		end = earlier
	}
	// Reserve time inside the bound to send a small error on a stalled upload.
	ctx, cancel := context.WithDeadline(r.Context(), end.Add(-min(100*time.Millisecond, end.Sub(start)/10)))
	defer cancel()
	ctrl := http.NewResponseController(w)
	w.Header().Set("Connection", "close")
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	code := http.StatusServiceUnavailable
	ctx, user, ns := ferryIdentity(ctx, r)
	defer func() { audit.AuditGQL(user, ns, code) }()
	reject := func(c int, problem *ferryError) {
		if sooner := time.Now().Add(100 * time.Millisecond); sooner.Before(end) {
			_ = ctrl.SetWriteDeadline(sooner)
		}
		code = c
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(problem)
	}
	fail := func(c int, category string) {
		reject(c, &ferryError{Category: category})
	}
	deadline, _ := ctx.Deadline()
	if ctrl.SetWriteDeadline(end) != nil || ctrl.SetReadDeadline(deadline) != nil {
		fail(503, "unavailable")
		return
	}

	if s == nil {
		fail(503, "unavailable")
		return
	}
	p := x.PrincipalFrom(ctx)
	if p == nil || ns == audit.UnknownNamespace || ns != s.ns || !s.disclose[user] || x.IsSuperAdmin(p.Groups) {
		fail(403, "access")
		return
	}
	if !ferryHeaders(r) {
		fail(400, "unsupported")
		return
	}
	s.stage("admission")
	if !s.reserve(ctx) {
		fail(408, "deadline")
		return
	}
	defer func() { <-s.slot }()
	if s.ts == 0 || s.hash == "" {
		fail(503, "unavailable")
		return
	}
	if r.ContentLength > ferryBytes {
		fail(413, "limit")
		return
	}
	stop := interruptFerryIO(ctx, ctrl.SetReadDeadline)
	s.stage("upload")
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, ferryBytes))
	stop()
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge):
		fail(413, "limit")
		return
	case ctx.Err() != nil || !time.Now().Before(deadline):
		fail(408, "deadline")
		return
	case err != nil || len(r.Trailer) > 0:
		fail(400, "input")
		return
	}
	s.stage("parse")
	table, responseCode, diagnostic := s.runFerry(ctx, string(body))
	if ctx.Err() != nil {
		fail(408, "deadline")
		return
	}
	if diagnostic != nil {
		reject(responseCode, diagnostic)
		return
	}
	s.stage("encode")
	out, err := json.Marshal(table)
	if ctx.Err() != nil {
		fail(408, "deadline")
		return
	}
	if err != nil {
		fail(503, "unavailable")
		return
	}
	code = http.StatusOK
	defer interruptFerryIO(ctx, ctrl.SetWriteDeadline)()

	if _, err := w.Write(out); err != nil {
		code = http.StatusRequestTimeout
	}
}

func (s *ferrySnapshot) runFerry(ctx context.Context, body string) (*ferryTable, int, *ferryError) {
	stmt, diagnostic := parseFerry(body, s.mapping)
	if diagnostic != nil {
		return nil, 400, diagnostic
	}
	if ctx.Err() != nil || !ferrySchema(ctx, s.ns, s.mapping) {
		return nil, 503, &ferryError{Category: "mapping"}
	}
	resp, err := (&edgraph.Server{}).ReadGQL(ctx, s.ns, s.ts, s.hash, s.mapping)
	if code, problem := s.checkSnapshot(resp, err); problem != nil {
		return nil, code, problem
	}
	table := s.project(ctx, resp.Json, stmt)
	if table == nil {
		return nil, 503, &ferryError{Category: "unavailable"}
	}
	return table, 200, nil
}

func (s *ferrySnapshot) checkSnapshot(resp *api.Response, err error) (int, *ferryError) {
	if status.Code(err) == codes.PermissionDenied {
		return 403, &ferryError{Category: "access"}
	}
	if err != nil || resp.GetTxn().GetStartTs() != s.ts || resp.GetTxn().GetHash() != s.hash {
		return 503, &ferryError{Category: "unavailable"}
	}
	return 200, nil
}

// A canceled request must wake a blocked socket even if the original
// deadline is seconds away. Join the callback before returning the writer.
func interruptFerryIO(ctx context.Context, deadline func(time.Time) error) func() {
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(done)
		_ = deadline(time.Now())
	})
	return func() {
		if !stop() {
			<-done
		}
	}
}
