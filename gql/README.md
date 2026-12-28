# Try GQL with Dgraph in an isolated test

Jo books the morning ferry F1 and the afternoon ferry F2. Sam joins Jo on F2. The ticket printer
needs three rows. Returning each sailing once would leave someone without a ticket.

This **developer experiment** runs a real Alpha (the data server) and Zero (the cluster coordinator)
on loopback. Only the isolated test registers `POST /gql`. Neither a regular server nor a server
built with `gql_experiment` exposes this route. There is no deployment or migration step for
applications.

## Predict the results

Read `deskQuery` in [demo_test.go](../dgraph/cmd/alpha/gql/ferry/demo_test.go) and `streetQuery` in
[walk_test.go](../dgraph/cmd/alpha/gql/ferry/walk_test.go). Each matches one directed link between
two typed records and returns the destination. Setup selects one mapping per process.

| Client action                                   | Expected result                                                                    |
| ----------------------------------------------- | ---------------------------------------------------------------------------------- |
| Read before adding links                        | HTTP 200 with a column `s` and no rows                                             |
| Print Jo’s and Sam’s tickets                    | `s = [F1 F2 F2]`                                                                   |
| Deliver to the library and clinic on Cedar Lane | `s = [CedarLane CedarLane]`. An extra link to a depot fails the street type check. |
| Sign in as a visitor who cannot read the link   | HTTP 403, even before adding links                                                 |
| Send the other mapping’s statement              | HTTP 400, `unsupported at 1,10`                                                    |

Alpha returns a JSON table of identifiers. If Cedar Lane has ID `0x61`, the driver gets
`{"columns":["s"],"rows":[["0x61"],["0x61"]]}`. The test checks the IDs with their repetitions in
any order and prints fixture names. IDs may change between runs.

## Run the examples

The command below runs the two HTTP walkthroughs, then
[fifteen more questions](#try-a-ride-a-trip-and-a-code-change) in a separate Go test client. To run
just the fifteen, change `for example in ferry street guides` to `for example in guides`.

Use Bash, Git and rootless Podman on Linux amd64 at the root of a clean checkout. The first build
can take several minutes. Only the image pull and the module download need a network. The latter
sees the module manifests and may receive proxy credentials from Podman. Use a trusted proxy. If it
is reachable only on the host network, setting `GQL_MODULE_NETWORK=host` also gives the download
container access to host services.

The build and tests run offline. Never publish ports, attach a database or use real credentials.
Each test creates temporary data and accounts, including a setup administrator. Discard an
interrupted run and start again. Keep raw logs private.

To investigate a failure in a private, unrecorded terminal, change `inspect=()` to `inspect=(-it)`
before running the command. A failed test then opens a shell in its container. Leave inspection off
in CI and shared terminals.

Go can report a timeout without printing `FAIL`. Run
`grep -aE -C 3 'FAIL|panic:|timed out' /tmp/run.log` to find failed checks, panics and timeouts. If
the cause is still unclear, read the full log with `more /tmp/run.log`. Type `exit` at the shell
prompt to discard the log and return the original test status.

```sh
(
set -euo pipefail
inspect=()
if ((${#inspect[@]})) && ! [[ -t 0 && -t 1 && -t 2 ]]; then
  echo "Use a private terminal for inspection." >&2
  exit 1
fi
test "$(podman info --format '{{.Host.Security.Rootless}}')" = true
revision=$(git rev-parse HEAD)
image=docker.io/library/golang@sha256:8c4f7ee39e95f12739404475e5be21f2be462ddeb4470eb0f88f5edbd330a375
podman image exists "$image" || podman pull "$image"
cache=$(podman volume create)
trap 'podman volume rm "$cache" >/dev/null' EXIT
git archive "$revision" go.mod go.sum |
  podman run --rm --pull=never -i --network="${GQL_MODULE_NETWORK:-private}" \
    --cap-drop=all --security-opt=no-new-privileges -v "$cache:/cache" \
    -e GOTOOLCHAIN=local -e GOMODCACHE=/cache/mod "$image" sh -ec '
      mkdir /tmp/deps
      cd /tmp/deps
      tar xf -
      go mod download
      go mod verify
    '
git archive "$revision" |
  podman run --rm --pull=never -i --network=none --http-proxy=false \
    -v "$cache:/cache" -e GOMODCACHE=/cache/mod -e GOCACHE=/cache/build \
    -e GOTOOLCHAIN=local -e GOPROXY=off -e GOFLAGS=-mod=readonly -e GOMAXPROCS=3 \
    "$image" sh -ec '
      umask 077
      mkdir /repo
      cd /repo
      tar xf -
      go build -o /cache/dgraph ./dgraph
      go test -tags=gql_experiment -c -o /cache/walk ./dgraph/cmd/alpha/gql/ferry
    '
for example in ferry street guides; do
  echo "Reading $example"
  podman run --rm "${inspect[@]}" --log-driver=none --pull=never --network=none --http-proxy=false \
    -v "$cache:/cache:ro" -e GOMAXPROCS=3 -e DGRAPH_GQL_ISOLATED=1 \
    -e DGRAPH_GQL_EXAMPLE="$example" "$image" sh -ec '
      umask 077
      ln -s /cache/dgraph /go/bin/dgraph
      cd /tmp
      if [ "$DGRAPH_GQL_EXAMPLE" = guides ]; then
        name=TestGQLExamples
        result="GQL (city|europe|bookstore)/"
      else
        name=TestFerryWalkthrough
        result="Walkthrough s ="
      fi
      /cache/walk -test.v -test.run "^${name}$" -test.timeout=5m >/tmp/run.log 2>&1 || {
        status=$?
        if [ -t 0 ]; then
          echo "$name failed. Inspect /tmp/run.log privately, then type exit." >&2
          sh -i || true
        fi
        exit "$status"
      }
      grep -aE "$result" /tmp/run.log
      grep -a "^--- PASS: $name " /tmp/run.log
    '
done
)
```

Check for an empty and a populated answer followed by a named pass for each mapping, then fifteen
result tables and a pass for `TestGQLExamples`. A skip gives no evidence that a server started.

## Try a ride, a trip and a code change

Look for these three lines in the output. Each question has its own subtest in
[`TestGQLExamples`](../dgraph/cmd/alpha/gql/ferry/examples_test.go).

| Question                                             | Find                      | What to look for                                                                                                                                            |
| ---------------------------------------------------- | ------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Can I reach the office in ten minutes with B closed? | `city/bridgeClosure`      | Yes. The eight-minute route goes via Station and Museum. The ride through Library takes eleven minutes.                                                     |
| How many countries use euros?                        | `europe/euroCounts`       | Five use EUR domestically. Three of those belong to the euro area and two of the three also belong to Schengen. One country has a shop observation for EUR. |
| Can I delete the old discount function?              | `bookstore/discountPaths` | Two paths from `POST /offers` and one from `GET /reports` still reach it.                                                                                   |

The test creates a fresh namespace for each graph. It loads the schema and data from the package’s
`testdata` directory. A reader with limited permissions runs a fixed DQL selection. The test checks
the result against a separate administrator read of the same static fixture. The
[test client](../dgraph/cmd/alpha/gql/internal/guide/run.go) then evaluates the GQL statements
locally, reusing the reader’s data. No GQL text goes to Alpha in this test. It assumes unchanged
data and permissions throughout.

To see what changes when bridge A closes instead, follow
[`TestBridgeDetour`](../dgraph/cmd/alpha/gql/city/guide_test.go). It changes the query and uses a
smaller map with a forbidden shortcut. The only legal ride left crosses B. The
[parser](../dgraph/cmd/alpha/gql/internal/guide/parse.go) covers the constructs used by the
examples, including bounded paths, optional links and conditional counts. Searches stop at 1,000
intermediate rows or 100,000 visits. The client works with small, trusted datasets only.

## What keeps the HTTP answer trustworthy?

The HTTP client signs in and sends plain text with `X-Dgraph-AccessToken`. The
[handler](../dgraph/cmd/alpha/gql/ferry/http_test.go) checks identity, tenant and permission to
disclose identifiers. The [read](../edgraph/gql.go) uses a fixed DQL selection at a verified
timestamp. It requires permission for both `dgraph.type` and the mapped link.
[Workers](../worker/gql.go) must have local assignments for those fields. The handler compares every
source and its destinations with the fixture before dropping the source column. Giving Jo’s first
ticket to Sam would otherwise produce the very same output.

Use only small, trusted fixtures with one Alpha, one Zero and no concurrent changes to data or
schema. [Setup](../dgraph/cmd/alpha/gql/ferry/setup_test.go) reads the inventory with elevated
access before enforcing limits. It allows at most 4,096 type memberships, 1,000 sources and 1,000
links. The handler serializes reads and caps the statement at 4,096 bytes and the result at 1,000
rows.

The [parser](../dgraph/cmd/alpha/gql/ferry/syntax_test.go) accepts a single pattern with
case-sensitive keywords and simple ASCII names. The HTTP mappings have no support for separately
numbered tickets on one link, paths, counting, updates or a changing timetable. This exercise
establishes no ISO conformance or production readiness.

## How much of a larger question fits in one link?

A cyclist needs a route to work. A list of roads leading into the office answers a smaller question.
[TestFerryDemo](../dgraph/cmd/alpha/gql/ferry/run_test.go) borrows links from three examples and
loads them as bookings, in both insertion orders. See `checkFerryMatrix` in
[matrix_test.go](../dgraph/cmd/alpha/gql/ferry/matrix_test.go).

| Example   | What the fixed read checks                                                                                                                       | What remains outside the read                                  |
| --------- | ------------------------------------------------------------------------------------------------------------------------------------------------ | -------------------------------------------------------------- |
| City      | Three roads lead to Office and one leads back to Harbour. Expect Office three times and Harbour once.                                            | Which route avoids the closed bridge?                          |
| Europe    | France, Denmark, Switzerland and Andorra together contribute six memberships. Schengen appears three times, the EU twice and the euro area once. | Which shops take euros and return change in francs?            |
| Bookstore | Two functions call `applyCoupon`. Only one direct call reaches `calculateDiscount` in this small graph.                                          | Which requests reach the old discount function along any path? |

Each package keeps the direct links and complete GQL questions in `example.go`. Its `Guide` in
`guide.go` pairs each full question with the expected rows. Start with
[city](../dgraph/cmd/alpha/gql/city/example.go) for four route questions,
[Europe](../dgraph/cmd/alpha/gql/europe/example.go) for six travel questions or
[bookstore](../dgraph/cmd/alpha/gql/bookstore/example.go) for five questions about code changes. The
adjacent `projection_test.go` checks the smaller answer independently of the server.

The [fifteen full questions](../dgraph/cmd/alpha/gql/ferry/guide_queries_test.go) keep their
original field names and patterns. `TestFerryWalkthrough` sends them to both fixed mappings in
separate runs, before and after loading links. Each must return HTTP 400 without dispatching a
worker task. A partial answer could send a cyclist onto the closed bridge.

## Where to look in the code

- [Mappings](mapping.go) define the two patterns. [Task checks](task.go) keep each read on the
  chosen tenant, timestamp and fields. [Tests](task_test.go) cover those limits and cancellation
  before a worker lookup.
- The [Alpha ferry tests](../dgraph/cmd/alpha/gql/ferry) contain the parser, HTTP handler, fixtures
  and both walkthroughs. Start with
  [TestFerryWalkthrough](../dgraph/cmd/alpha/gql/ferry/run_test.go).
- The [mutation tests](../systest/gql) follow the same directory structure. For example,
  [TestEuropeMutation](../systest/gql/europe/mutation_test.go) drops a repeated membership.
  `TestGroupMemberships` must catch the missing row.
- The [query server](../edgraph/gql.go), [worker](../worker/gql.go) and
  [audit logger](../audit/gql.go) keep small adapters next to the private state they use. For
  example, the worker checks both grants under the same lock.

## Other checks for maintainers

See [which GQL checks a change needs](../ci/gql/README.md) to preview the GitHub Actions selection,
interpret a surviving mutation or reproduce a JUnit report with rootless Podman.

In the same offline build environment, run
`go test -count=1 -tags=gql_experiment ./worker ./gql ./dgraph/cmd/alpha/gql/...` without the
isolation flag for the ordinary package tests and parser seeds. For mutation testing, set
`DGRAPH_GQL_ISOLATED=1` in an offline build container and run
`go test -tags=gql_experiment -p 1 -count=1 -timeout=12m ./systest/gql/...`. Each baseline must pass
and each temporary replacement must fail its named test.

To focus on one example, replace the final `...` with `city`, `europe`, `bookstore` or `ferry`. The
shared worker, search limit and task mutations stay in `systest/gql`.

For the larger live checks, run each test alone in a fresh test container as above. Use
`TestFerryDemo` with a ten-minute timeout to exercise limits, cancellation, permission changes and
loss of Zero. Use `TestFerryClients` twice, compiling once with `gql_clients` and once with
`gql_experiment`, to check DQL and GraphQL access and updates with no GQL route mounted.
