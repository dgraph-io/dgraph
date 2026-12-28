//go:build gql_experiment

/*
 * SPDX-License-Identifier: Apache-2.0
 */

package mutation

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// Check runs one named test in dir, then runs it again with one change to
// a source file relative to dir. The original source stays untouched.
func Check(t *testing.T, dir, file, test, before, after string) {
	t.Helper()
	if os.Getenv("DGRAPH_GQL_ISOLATED") != "1" {
		t.Skip("requires a disposable networkless container")
	}
	source, err := filepath.Abs(filepath.Join(dir, file))
	require.NoError(t, err)
	body, err := os.ReadFile(source)
	require.NoError(t, err)
	require.Equal(t, 1, strings.Count(string(body), before), "expected one mutation site")

	temp := t.TempDir()
	replacement := filepath.Join(temp, filepath.Base(source))
	mutant := strings.Replace(string(body), before, after, 1)
	require.NoError(t, os.WriteFile(replacement, []byte(mutant), 0600))
	config, err := json.Marshal(map[string]map[string]string{"Replace": {source: replacement}})
	require.NoError(t, err)
	overlay := filepath.Join(temp, "overlay.json")
	require.NoError(t, os.WriteFile(overlay, config, 0600))

	run := func(extra ...string) (string, error) {
		args := []string{"test", "-mod=readonly", "-p", "1", "-tags=gql_experiment",
			"-count=1", "-v", "-run", "^" + test + "$"}
		cmd := exec.CommandContext(t.Context(), "go", append(args, extra...)...)
		cmd.Dir = dir
		output, err := cmd.CombinedOutput()
		return string(output), err
	}
	baseline, err := run()
	require.NoError(t, err, "%s", baseline)
	require.Contains(t, baseline, "--- PASS: "+test+" (")

	output, err := run("-overlay=" + overlay)
	require.Error(t, err, "mutation survived")
	// A build error or a missing test cannot count as a detected fault.
	require.Contains(t, output, "--- FAIL: "+test+" (")
}
