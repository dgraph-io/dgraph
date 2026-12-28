// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bufio"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

type result struct {
	status  string
	seconds float64
}

func related(cases map[string]scenario, name string) bool {
	for key := range cases {
		if strings.HasPrefix(name, key+"/") || strings.HasPrefix(key, name+"/") {
			return true
		}
	}
	return false
}

// Only terminal events for known names count. A child assertion belongs to
// its named parent. Keep raw logs, credentials and unknown names private.
func collect(in io.Reader, cases map[string]scenario) (map[string]result, error) {
	results := make(map[string]result)
	survived := make(map[string]bool)
	scanner := bufio.NewScanner(in)
	scanner.Buffer(nil, 4<<20)
	for scanner.Scan() {
		var e struct {
			Action, Test, Output string
			Elapsed              float64
		}
		if json.Unmarshal(scanner.Bytes(), &e) != nil || e.Test == "" {
			continue
		}
		if e.Action == "output" {
			if strings.Contains(e.Output, "mutation survived") {
				survived[e.Test] = true
			}
			continue
		}
		var status string
		switch e.Action {
		case "pass":
			status = "Passed"
		case "fail":
			status = "Failed"
			if survived[e.Test] {
				status = "Mutation survived"
			}
		case "skip":
			status = "Skipped"
		default:
			continue
		}
		if _, ok := cases[e.Test]; !ok {
			if !related(cases, e.Test) {
				results["Inventory"] = result{status: "Unregistered"}
			}
			continue
		}
		if _, exists := results[e.Test]; exists {
			status = "Duplicate result"
		}
		results[e.Test] = result{status, e.Elapsed}
	}
	return results, scanner.Err()
}

type failure struct {
	Message string `xml:"message,attr"`
	Detail  string `xml:",chardata"`
}
type testCase struct {
	Class   string   `xml:"classname,attr"`
	Name    string   `xml:"name,attr"`
	Time    float64  `xml:"time,attr"`
	Failure *failure `xml:"failure,omitempty"`
	Detail  string   `xml:"system-out"`
}
type totals struct {
	Tests    int     `xml:"tests,attr"`
	Failures int     `xml:"failures,attr"`
	Errors   int     `xml:"errors,attr"`
	Time     float64 `xml:"time,attr"`
}
type testSuite struct {
	totals
	Name     string     `xml:"name,attr"`
	TestsRun []testCase `xml:"testcase"`
}
type junit struct {
	XMLName xml.Name `xml:"testsuites"`
	totals
	Suite testSuite `xml:"testsuite"`
}

func report(id string, results map[string]result, processFailed bool) (junit, string) {
	cases := suites[id].cases
	suite := testSuite{Name: "gql." + id}
	var rows strings.Builder
	add := func(name string, c scenario, r result) {
		if r.status == "" {
			r.status = "Missing"
		}
		detail := fmt.Sprintf("%s\nExpected — %s\nRisk — %s", c.purpose, c.expected, c.risk)
		test := testCase{Class: suite.Name, Name: name, Time: r.seconds, Detail: detail}
		if r.status != "Passed" {
			suite.Failures++
			test.Failure = &failure{r.status, detail}
		}
		suite.Tests++
		suite.Time += r.seconds
		suite.TestsRun = append(suite.TestsRun, test)
		fmt.Fprintf(&rows, "| %s | %s <br> `%s` | %s | %s |\n", r.status, c.purpose, name, c.expected, c.risk)
	}
	if r, ok := results["Inventory"]; ok {
		add("Inventory", scenario{"Explain each selected check to reviewers.",
			"Register each new test or question in cases.go.",
			"A new check could disappear from the report."}, r)
	}
	if id == "resilience" && processFailed && len(results) == 0 {
		add("TestFerryDemo", scenario{"Start the ticket desk and check permissions before exercising limits.",
			"The build, cluster setup and initial access checks complete.",
			"The desk may be unavailable or the wrong reader could see tickets."}, result{status: "Stopped before subtests"})
	}
	for _, name := range slices.Sorted(maps.Keys(cases)) {
		add(name, cases[name], results[name])
	}
	if processFailed && suite.Failures == 0 {
		add("SuiteExit", scenario{"Verify the whole process, including setup and shutdown.",
			"Go exits successfully after every required check.",
			"An additional test or cleanup failure could be hidden."}, result{status: "Process failed"})
	}
	summary := fmt.Sprintf("### %s — %d/%d passed\n\n| Result | Check and purpose | Expected behavior | Risk if broken |\n| --- | --- | --- | --- |\n%s\n",
		id, suite.Tests-suite.Failures, suite.Tests, rows.String())
	return junit{totals: suite.totals, Suite: suite}, summary
}

func run(cmd *exec.Cmd, id, dir string, out io.Writer) error {
	stream, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		return err
	}
	results, readErr := collect(stream, suites[id].cases)
	if readErr != nil {
		_ = cmd.Process.Kill()
	}
	processErr := cmd.Wait()
	doc, summary := report(id, results, processErr != nil || readErr != nil)
	body, err := xml.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(dir, id+".xml"), append([]byte(xml.Header), body...), 0600); err != nil {
		return err
	}
	if _, err = io.WriteString(out, summary); err != nil {
		return err
	}
	if doc.Failures > 0 {
		return fmt.Errorf("%s failed %d of %d checks", id, doc.Failures, doc.Tests)
	}
	return nil
}
