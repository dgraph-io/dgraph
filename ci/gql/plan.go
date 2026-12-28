// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
)

const alpha = "dgraph/cmd/alpha/gql/"

var (
	domains    = []string{"city", "europe", "bookstore"}
	httpChecks = []string{"unit-ferry", "mutations-ferry", "ferry", "street", "resilience"}
	examples   = []string{"examples-city", "examples-europe", "examples-bookstore"}
)

// affected returns suite IDs and an explanation. Neither is derived from
// untrusted path text. Prefer full GQL coverage at shared boundaries.
func affected(path string) ([]string, string) {
	if strings.HasSuffix(path, ".md") {
		return nil, ""
	}
	switch path {
	case "ci/gql/main_test.go":
		return nil, "The selection job runs the CI tests directly."
	case "systest/gql/mutation_test.go":
		return []string{"mutations-core"}, "The shared fault cases changed."
	case "gql/task_test.go":
		return []string{"unit-task", "mutations-core"}, "Task isolation has dedicated fault cases."
	case alpha + "ferry/examples_test.go":
		return examples, "The three examples share the same reader setup."
	case alpha + "ferry/limits_test.go", alpha + "ferry/access_test.go":
		return []string{"resilience"}, "The ticket desk checks outages and changes in access."
	case alpha + "ferry/parser_test.go", alpha + "ferry/projection_test.go":
		return []string{"unit-ferry", "mutations-ferry"}, "Ticket assertions detect deliberate faults."
	case alpha + "ferry/http_test.go":
		return slices.Concat(httpChecks, examples), "The HTTP handler and guide readers share identity checks."
	case alpha + "ferry/syntax_test.go", alpha + "ferry/setup_test.go":
		return httpChecks, "Both fixed mappings use the same HTTP read."
	case alpha + "internal/guide/guide_test.go":
		return []string{"unit-guide", "mutations-core"}, "The search limits have a mutation check."
	case alpha + "internal/guide/parse.go", alpha + "internal/guide/run.go":
		tests := []string{"unit-guide", "mutations-core"}
		for _, d := range domains {
			tests = append(tests, "unit-"+d, "mutations-"+d, "examples-"+d)
		}
		return tests, "All three graphs use the same local GQL interpreter."
	}
	if strings.HasPrefix(path, "systest/gql/internal/mutation/") {
		var tests []string
		for name := range suites {
			if strings.HasPrefix(name, "mutations-") {
				tests = append(tests, name)
			}
		}
		return tests, "The mutation harness runs every deliberate fault."
	}
	for _, d := range []string{"city", "europe", "bookstore", "ferry"} {
		if strings.HasPrefix(path, "systest/gql/"+d+"/") {
			return []string{"mutations-" + d}, "The " + d + " fault cases changed."
		}
	}
	for _, d := range domains {
		file, ok := strings.CutPrefix(path, alpha+d+"/")
		if !ok {
			continue
		}
		if strings.HasPrefix(file, "testdata/") {
			return []string{"examples-" + d}, "Only the live " + d + " questions use this dataset."
		}
		tests := []string{"unit-" + d, "mutations-" + d}
		if strings.HasSuffix(file, "_test.go") {
			return tests, "The " + d + " tests also detect faults in their package."
		}
		tests = append(tests, "examples-"+d, "unit-ferry", "ferry", "street")
		if file != "guide.go" {
			tests = append(tests, "resilience")
		}
		return tests, "The " + d + " inputs also feed the fixed HTTP readers."
	}
	if strings.HasPrefix(path, "worker/gql") && strings.HasSuffix(path, "_test.go") {
		return []string{"unit-worker", "mutations-core"}, "Worker permissions have dedicated fault cases."
	}
	for _, prefix := range []string{"ci/gql/", "gql/", alpha, "systest/gql/", "worker/gql", "edgraph/gql",
		"audit/gql.go", "edgraph/access.go", "edgraph/server.go", "worker/task.go", ".github/workflows/ci-dgraph-gql.yml"} {
		if strings.HasPrefix(path, prefix) {
			return slices.Collect(maps.Keys(suites)), "Shared GQL code or CI changed. Check all GQL boundaries."
		}
	}
	return nil, ""
}

type job struct {
	Group  string `json:"group"`
	Suites string `json:"suites"`
}

func plan(paths []string, all bool) ([]job, string) {
	selected := map[string]bool{}
	reasons := map[string]bool{}
	if all {
		for id := range suites {
			selected[id] = true
		}
		reasons["Manual run or no comparison revision. Run all GQL checks."] = true
	}
	for _, path := range paths {
		tests, why := affected(path)
		if why != "" {
			reasons[why] = true
		}
		for _, name := range tests {
			selected[name] = true
		}
	}
	if len(reasons) == 0 {
		reasons["No executable GQL changes."] = true
	}
	var checks, live, omitted []string
	for _, name := range slices.Sorted(maps.Keys(suites)) {
		switch {
		case !selected[name]:
			omitted = append(omitted, name)
		case suites[name].pkg == "":
			live = append(live, name)
		default:
			checks = append(checks, name)
		}
	}
	jobs := []job{}
	if len(checks) > 0 {
		jobs = append(jobs, job{"checks", strings.Join(checks, " ")})
	}
	if len(live) > 0 {
		jobs = append(jobs, job{"live", strings.Join(live, " ")})
	}
	list := func(names []string) string {
		if len(names) == 0 {
			return "none"
		}
		return strings.Join(names, ", ")
	}
	summary := fmt.Sprintf("## GQL test selection\n\n%s\n\n**Selected** — %s\n\n**Omitted** — %s",
		strings.Join(slices.Sorted(maps.Keys(reasons)), " "), list(slices.Sorted(maps.Keys(selected))), list(omitted))
	return jobs, summary
}

func writePlan(in io.Reader, out io.Writer, all bool) error {
	var paths []string
	if !all {
		data, err := io.ReadAll(in)
		if err != nil {
			return err
		}
		paths = strings.Split(string(data), "\x00")
	}
	jobs, summary := plan(paths, all)
	matrix, err := json.Marshal(map[string][]job{"include": jobs})
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "matrix=%s\nactive=%t\nsummary<<END_PLAN\n%s\nEND_PLAN\n", matrix, len(jobs) > 0, summary)
	return err
}
