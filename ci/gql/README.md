# Which GQL checks does this change need?

Suppose you edit only the city map to correct the travel time over bridge B. The
[GQL workflow](../../.github/workflows/ci-dgraph-gql.yml) selects the four city questions. Open
**Select GQL checks from the diff** in the Actions summary to see why it chose those questions and
which checks it left out. Open **GQL live** to see whether the rider can still reach work by 09:00.

## Read the result

Each row names the Go test, explains why it matters and gives the expected behavior and the risk if
it breaks. The **gql-junit-checks** and **gql-junit-live** artifacts contain one JUnit XML file per
selected suite. Only jobs with work produce an artifact. GitHub keeps these reports for 14 days.

| Result                        | How to investigate                                                                                                                                                           |
| ----------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Failed                        | Find the named Go test. For a mutation, check that the original test passed and the modified code compiled before treating the result as a problem with the assertion.       |
| Mutation survived             | The mutation test failed. For example, `TestBridgeAccessMutation` fails if `TestBridgeDetour` still passes after the road filter that blocks forbidden shortcuts is removed. |
| Skipped, missing or duplicate | The run did not establish one result for the named case. Check the build, isolation flag and test selection.                                                                 |
| Unregistered                  | A selected package ran a test without a matching explanation. Add the user scenario to [cases.go](cases.go).                                                                 |
| Process failed                | Check setup and teardown. A failed Go process still fails CI when every listed assertion passed.                                                                             |

Raw logs can contain credentials. CI publishes only reviewed descriptions and outcomes. Rerun
[unit and mutation tests](../../gql/README.md#other-checks-for-maintainers) privately. For a failed
[live walkthrough](../../gql/README.md#run-the-examples), set `inspect=(-it)` in the local command
to inspect `/tmp/run.log` inside the container. Type `exit` to discard the log and return the test’s
failure status. Never attach raw logs to a report.

## How selection works

The workflow watches the GQL packages, their Dgraph integration files and this CI code on pull
requests into `main` or `release/**` and pushes to those branches or `feat/gql*`. It compares the
pull request’s proposed merge with its base or a push with its previous tip. A rename checks both
paths. Manual runs and pushes without an available comparison revision run all GQL checks.

| Change                                        | Selected work                                                                      |
| --------------------------------------------- | ---------------------------------------------------------------------------------- |
| Only the city RDF or schema                   | Run the city questions against a fresh database.                                   |
| Only a bookstore mutation                     | Check the bookstore faults and their baseline tests. No server build is needed.    |
| Local pattern parser                          | Check the interpreter and the three examples, including their fault cases.         |
| Shared request routing or the workflow itself | Run all GQL checks, including the two client builds, permissions and loss of Zero. |

The [selector](plan.go) takes the union for mixed changes. **GQL checks** runs unit and mutation
tests. **GQL live** starts Alpha and Zero in a fresh container per suite. Both jobs use rootless
Podman and run tests offline after downloading the image and Go modules. The separate **Trunk Code
Quality (GQL)** job downloads the pinned Trunk CLI and its linters inside a rootless container. It
checks changed GQL files using the repository’s lint settings and fails on new issues. The Go test
jobs explicitly enable the experimental build tags. Pull requests into `main` already get the
repository’s Trunk check. Only a push to upstream Dgraph’s `main` can send JUnit results to Trunk
Analytics. An upload failure does not change the test verdict.

## Lint the experimental packages

If you see `build constraints exclude all Go files` for the city package, the linter could not
inspect the route tests. In a development container with the Go modules and the
[pinned linter](../../.trunk/trunk.yaml), run this from the repository root to include the
experimental packages.

```sh
golangci-lint run --config .trunk/configs/.golangci.json --build-tags=gql_experiment \
  ./gql/... ./dgraph/cmd/alpha/gql/... ./systest/gql/...
```

## Reproduce a selection locally

Use a clean, reviewed checkout on Linux with Bash, Git and rootless Podman. The shell script runs on
the host. The containers within a job share a temporary writable volume. Use a disposable VM for
unfamiliar changes. From the repository root, preview the selection compared with your local `main`
branch.

```sh
git diff --name-only -z --no-renames main HEAD | bash ci/gql/run.sh --plan
```

To run just the city ride and bookstore fault checks from the committed tree, choose a **new**
report directory. Omit `GQL_SUITES` to run the full GQL selection.

```sh
GQL_SUITES="examples-city mutations-bookstore" bash ci/gql/run.sh /tmp/gql-results
```

Read `/tmp/gql-results/summary.md` and the adjacent XML files. When adding a shared helper, review
its callers in [plan.go](plan.go) and extend the [selection tests](main_test.go) so that future
changes reach every affected suite.
