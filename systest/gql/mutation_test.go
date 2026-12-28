//go:build gql_experiment

/*
 * SPDX-License-Identifier: Apache-2.0
 */

package gql

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

type fault struct {
	name, file, test, before, after string
}

// TestGQLMutations tests whether tests detect weakened safeguards. A missed
// fault could print the wrong ticket or reveal a booking to an unauthorized reader.
// Each test must pass first, then fail by name with one temporary source replacement.
func TestGQLMutations(t *testing.T) {
	const ferry = "../../dgraph/cmd/alpha/gql/ferry/"
	faults := []fault{
		{"ignore the final fixture commit", ferry + "setup_test.go", "TestFerrySetupCancellation",
			"WaitForTs(ctx, commit)", "WaitForTs(ctx, 0)"},
		{"count bookings in the street inventory", ferry + "setup_test.go", "TestFerryMappings",
			"m.Predicate, m.Predicate, m.Selection()", `"booked", m.Predicate, m.Selection()`},
		{"unbound return", ferry + "syntax_test.go", "TestParseFerryDiagnostics",
			"got != stmt.target", "false"},
		{"wrong passenger", ferry + "http_test.go", "TestFerryProjection",
			"!slices.Equal(targets, want)", "false"},
		{"assume the default tenant", ferry + "observe_test.go", "TestFerryAttribution",
			"e.Namespace != nil &&", ""},
		{"ignore an extra identifier", ferry + "matrix_test.go", "TestFerryColumn",
			"len(row) != 1", "len(row) < 1"},
		{"allow a stale snapshot", "../../gql/task.go", "TestReadScope",
			"q.ReadTs == r.ts", "true"},
		{"accept another local predicate", "../../gql/task.go", "TestReadScope",
			"q.Attr == x.NamespaceAttr(r.ns, r.link)", "true"},
		{"read streets on a booking grant", "../../worker/gql.go", "TestFerryReadPolicy",
			"granted(predicate)", `granted("booked")`},
		{"either grant", "../../worker/gql.go", "TestFerryReadPolicy",
			`granted(gql.TypePredicate) && granted(predicate)`, `granted(gql.TypePredicate) || granted(predicate)`},
	}
	if os.Getenv("DGRAPH_GQL_ISOLATED") != "1" {
		t.Skip("requires a disposable networkless container")
	}
	for _, tc := range faults {
		t.Run(tc.name, func(t *testing.T) {
			source, err := filepath.Abs(tc.file)
			require.NoError(t, err)
			body, err := os.ReadFile(source)
			require.NoError(t, err)
			require.Equal(t, 1, strings.Count(string(body), tc.before), "expected one mutation site")

			dir := t.TempDir()
			replacement := filepath.Join(dir, filepath.Base(source))
			mutant := strings.Replace(string(body), tc.before, tc.after, 1)
			require.NoError(t, os.WriteFile(replacement, []byte(mutant), 0600))
			config, err := json.Marshal(map[string]map[string]string{"Replace": {source: replacement}})
			require.NoError(t, err)
			overlay := filepath.Join(dir, "overlay.json")
			require.NoError(t, os.WriteFile(overlay, config, 0600))

			run := func(extra ...string) (string, error) {
				args := []string{"test", "-mod=readonly", "-p", "1", "-tags=gql_experiment",
					"-count=1", "-v", "-run", "^" + tc.test + "$"}
				cmd := exec.CommandContext(t.Context(), "go", append(args, extra...)...)
				cmd.Dir = filepath.Dir(source)
				output, err := cmd.CombinedOutput()
				return string(output), err
			}
			baseline, err := run()
			require.NoError(t, err, "%s", baseline)
			require.Contains(t, baseline, "--- PASS: "+tc.test+" (")

			output, err := run("-overlay=" + overlay)
			require.Error(t, err, "mutation survived")
			// A build error or a missing test cannot count as a detected fault.
			require.Contains(t, output, "--- FAIL: "+tc.test+" (")
		})
	}
}
