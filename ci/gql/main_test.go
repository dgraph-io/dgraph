// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestSelection tests that a rider's map edit runs only the city checks.
// A renamed file can affect two graphs, so a mixed change must also start
// the bookstore fault checks without scheduling unrelated work.
func TestSelection(t *testing.T) {
	city := alpha + "city/testdata/city.rdf"
	shop := "systest/gql/bookstore/mutation_test.go"
	for _, tc := range []struct {
		paths []string
		want  []job
	}{
		{[]string{"docs/gql/README.md", "worker/unrelated.go"}, nil},
		{[]string{city}, []job{{"live", "examples-city"}}},
		{[]string{city, shop, city}, []job{{"checks", "mutations-bookstore"}, {"live", "examples-city"}}},
		{[]string{alpha + "ferry/http_test.go"}, []job{{"checks", "mutations-ferry unit-ferry"}, {"live", "examples-bookstore examples-city examples-europe ferry resilience street"}}},
	} {
		got, _ := plan(tc.paths, false)
		if !slices.Equal(got, tc.want) {
			t.Errorf("%v selected %v, want %v", tc.paths, got, tc.want)
		}
	}
	full, _ := plan(nil, true)
	shared, _ := plan([]string{"edgraph/server.go"}, false)
	if len(full) != 2 || !slices.Equal(full, shared) {
		t.Fatal("shared request changes must exercise every GQL suite")
	}
	if !slices.Contains(command("examples-city").Args, "^TestGQLExamples$/^city$") ||
		!slices.Contains(command("mutations-bookstore").Args, "./systest/gql/bookstore") {
		t.Fatal("wrong Go test selection")
	}
}

// TestPlanOutput tests the Git-to-Actions handoff for a tricky filename.
// A contributor can rename a file with a newline without changing the job
// outputs. Only the known suite names should reach the matrix.
func TestPlanOutput(t *testing.T) {
	input := alpha + "city/testdata/ride\nactive=false\x00systest/gql/europe/mutation_test.go\x00"
	var out bytes.Buffer
	if err := writePlan(strings.NewReader(input), &out, false); err != nil {
		t.Fatal(err)
	}
	line, _, _ := strings.Cut(out.String(), "\n")
	var m struct{ Include []job }
	if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "matrix=")), &m); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(m.Include, []job{{"checks", "mutations-europe"}, {"live", "examples-city"}}) ||
		strings.Contains(out.String(), "active=false") {
		t.Fatalf("unexpected selection %v", m)
	}
}

// TestIncompleteRun tests missing, skipped and duplicate ticket results.
// A clerk needs a reliable answer. The report must fail even when a test
// process exits successfully without performing its check.
func TestIncompleteRun(t *testing.T) {
	for _, events := range []string{"", "skip", "fail", "pass pass"} {
		var in bytes.Buffer
		for _, action := range strings.Fields(events) {
			in.WriteString(`{"Test":"TestFerryWalkthrough","Action":"` + action + `"}` + "\n")
		}
		results, err := collect(&in, suites["ferry"].cases)
		if err != nil {
			t.Fatal(err)
		}
		doc, _ := report("ferry", results, false)
		if doc.Failures != 1 {
			t.Errorf("%q should fail the ticket check", events)
		}
	}
}

// TestProcessFailure tests a shutdown failure and a failed cluster setup.
// Operators need to know why a complete ticket run cannot be trusted. Both
// reports must fail and an early stop must explain the permission checks.
func TestProcessFailure(t *testing.T) {
	doc, _ := report("ferry", map[string]result{"TestFerryWalkthrough": {status: "Passed"}}, true)
	if doc.Failures != 1 {
		t.Fatal("process failure hidden")
	}
	doc, summary := report("resilience", nil, true)
	if doc.Failures == 0 || !strings.Contains(summary, "permissions") {
		t.Fatal("missing setup explanation")
	}
}

// TestMutationOutcome tests a surviving mutation and a build failure.
// Reviewers need to know whether a forbidden shortcut actually escaped
// detection. Only a passing mutant should carry the survivor label.
func TestMutationOutcome(t *testing.T) {
	for output, want := range map[string]string{"mutation survived": "Mutation survived", "build failed": "Failed"} {
		in := strings.NewReader(`{"Test":"TestBridgeAccessMutation","Action":"output","Output":"` + output + `"}
{"Test":"TestBridgeAccessMutation","Action":"fail"}`)
		got, err := collect(in, suites["mutations-city"].cases)
		if err != nil || got["TestBridgeAccessMutation"].status != want {
			t.Errorf("want %s, got %v", want, got)
		}
	}
}

// TestReportFiles tests a child process through to the published XML and
// summary. A rider needs to see the failed bridge check and its consequences.
// The reports must retain all four outcomes and exclude private log text.
func TestReportFiles(t *testing.T) {
	dir := t.TempDir()
	const id = "examples-city"
	var stream, summary bytes.Buffer
	for name := range suites[id].cases {
		action := "pass"
		if strings.HasSuffix(name, "/bridgeClosure") {
			action = "fail"
		}
		stream.WriteString(`{"Action":"output","Test":"` + name + `","Output":"private-marker"}` + "\n")
		stream.WriteString(`{"Action":"` + action + `","Test":"` + name + `","Elapsed":0.1}` + "\n")
	}
	stream.WriteString(`{"Action":"pass","Test":"unknown-private-marker"}` + "\n")
	cmd := exec.CommandContext(t.Context(), "cat")
	cmd.Stdin = &stream
	if err := run(cmd, id, dir, &summary); err == nil {
		t.Fatal("expected a failed run")
	}
	body, err := os.ReadFile(filepath.Join(dir, id+".xml"))
	if err != nil {
		t.Fatal(err)
	}
	var doc junit
	if err = xml.Unmarshal(body, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Tests != 5 || doc.Failures != 2 || len(doc.Suite.TestsRun) != 5 {
		t.Fatalf("incorrect totals %+v", doc.totals)
	}
	for _, text := range []string{string(body), summary.String()} {
		for _, want := range []string{"bridgeClosure", "eight minutes", "late", "Unregistered"} {
			if !strings.Contains(text, want) {
				t.Errorf("missing %s", want)
			}
		}
		if strings.Contains(text, "private-marker") {
			t.Fatal("private output in report")
		}
	}
}

// TestCIMutations tests the tests that select work and enforce complete
// results. Sending a city edit to Europe or turning a missing ticket green
// must break its named test after the unchanged source passes.
func TestCIMutations(t *testing.T) {
	for _, tc := range []struct{ source, detector, before, after string }{
		{"plan.go", "TestSelection", `return []string{"examples-" + d}`, `return []string{"examples-europe"}`},
		{"report.go", "TestIncompleteRun", `r.status = "Missing"`, `r.status = "Passed"`},
	} {
		t.Run(tc.detector, func(t *testing.T) {
			source, err := filepath.Abs(tc.source)
			if err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(source)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Count(string(data), tc.before) != 1 {
				t.Fatal("expected one mutation site")
			}
			dir := t.TempDir()
			file := filepath.Join(dir, tc.source)
			if err = os.WriteFile(file, []byte(strings.Replace(string(data), tc.before, tc.after, 1)), 0600); err != nil {
				t.Fatal(err)
			}
			overlay := filepath.Join(dir, "overlay.json")
			config, err := json.Marshal(map[string]map[string]string{"Replace": {source: file}})
			if err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(overlay, config, 0600); err != nil {
				t.Fatal(err)
			}
			for _, mutated := range []bool{false, true} {
				args := []string{"test", "-count=1", "-v", "-run", "^" + tc.detector + "$"}
				expected := "--- PASS: " + tc.detector + " ("
				if mutated {
					args = append(args, "-overlay="+overlay)
					expected = "--- FAIL: " + tc.detector + " ("
				}
				out, err := exec.CommandContext(t.Context(), "go", args...).CombinedOutput()
				if (err != nil) != mutated || !bytes.Contains(out, []byte(expected)) {
					t.Fatalf("expected %s", expected)
				}
			}
		})
	}
}
