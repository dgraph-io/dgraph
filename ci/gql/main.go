// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
)

func command(id string) *exec.Cmd {
	tag := "gql_experiment"
	if id == "clients-baseline" {
		tag = "gql_clients"
	}
	args := []string{"test", "-json", "-count=1", "-timeout=15m", "-tags=" + tag}
	pkg := suites[id].pkg
	switch id {
	case "unit-worker":
		args = append(args, "-run", "^TestFerry")
	case "unit-ferry":
		args = append(args, "-skip", "^(TestFerryWalkthrough|TestFerryClients|TestGQLExamples|TestFerryDemo)$")
	}
	if pkg == "" {
		pkg = suites["unit-ferry"].pkg
		root, _, _ := strings.Cut(slices.Sorted(maps.Keys(suites[id].cases))[0], "/")
		pattern := "^" + regexp.QuoteMeta(root) + "$"
		if domain, ok := strings.CutPrefix(id, "examples-"); ok {
			pattern += "/^" + regexp.QuoteMeta(domain) + "$"
		}
		args = append(args, "-run", pattern)
	}
	cmd := exec.Command("go", append(args, pkg)...)
	cmd.Env = append(os.Environ(), "PATH=/cache:"+os.Getenv("PATH"))
	if !strings.HasPrefix(id, "unit-") {
		cmd.Env = append(cmd.Env, "DGRAPH_GQL_ISOLATED=1")
	}
	if id == "ferry" || id == "street" {
		cmd.Env = append(cmd.Env, "DGRAPH_GQL_EXAMPLE="+id)
	}
	return cmd
}

func prepare(ids []string) error {
	if len(ids) == 0 {
		return errors.New("empty GQL selection")
	}
	live := false
	for _, id := range ids {
		s, ok := suites[id]
		if !ok {
			return errors.New("unknown GQL suite")
		}
		live = live || s.pkg == ""
	}
	if live {
		build := exec.Command("go", "build", "-o", "/cache/dgraph", "./dgraph")
		build.Stderr = os.Stderr
		return build.Run()
	}
	return nil
}

func execute(args []string) error {
	if len(args) == 0 {
		return errors.New("expected a command or GQL suite")
	}
	switch args[0] {
	case "plan":
		return writePlan(os.Stdin, os.Stdout, slices.Contains(args[1:], "--all"))
	case "list":
		fmt.Println(strings.Join(slices.Sorted(maps.Keys(suites)), " "))
		return nil
	case "prepare":
		return prepare(strings.Fields(os.Getenv("GQL_SUITES")))
	}
	id := args[0]
	if _, ok := suites[id]; !ok {
		return errors.New("unknown GQL suite")
	}
	return run(command(id), id, "/cache", os.Stdout)
}

func main() {
	if err := execute(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
