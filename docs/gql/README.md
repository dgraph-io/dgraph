# One ticket per booking

<!-- markdownlint-disable-file MD013 -->

Two people book the same sailing. A timetable should list it once. A ticket printer needs it twice.
How can [Graph Query Language (GQL)](terminology.md#asking-the-question) preserve both bookings in
Dgraph? This example explores one part of
[Dgraph issue #9362](https://github.com/dgraph-io/dgraph/issues/9362).

**Start with [Jo and Sam at the ticket desk](01-tickets.md).** You can check the answer on paper,
then [run the GQL walkthrough](../../gql/README.md) to see the same read handle two deliveries on a
shared street. The same command runs [fifteen questions](03-examples.md) in a Go test client, from
avoiding a closed bridge to spotting code that still calls an old function. A regular Dgraph server
has no GQL endpoint.

## Reading order

| Chapter                                           | Question                                                                          |
| ------------------------------------------------- | --------------------------------------------------------------------------------- |
| [1. Can the clerk trust the list?](01-tickets.md) | How can three correct sailing numbers hide a ticket assigned to the wrong person? |
| [2. Two stops on Cedar Lane](02-evidence.md)      | Why does the driver see two stops when the street name is the same?               |
| [3. Fifteen harder questions](03-examples.md)     | Which questions need more than one link?                                          |
| [4. Can Jo cancel one ticket?](04-follow-up.md)   | What would two numbered tickets for the same sailing require?                     |
| [From observations to code](05-contribution.md)   | Which test catches a ticket assigned to the wrong passenger?                      |

**Alpha** stores the bookings and answers the clerk. **Zero** coordinates the cluster and gives
Alpha a timestamp for a consistent view. Both are Dgraph commands. See the
[glossary](terminology.md) for a practical example of each term.

## Run the DQL examples

Choose [a bike ride](examples/city/README.md), [a European trip](examples/europe/README.md) or
[a bookstore change](examples/codebase/README.md). Each workbook links to the schema and data used
by the Go tests and includes DQL queries and answers. Work in a disposable container or VM with only
loopback networking, no published ports and no existing data. These teaching fixtures run **without
access controls**. Never use them against a shared service. The separate GQL tests require access
controls.

Build the regular Dgraph binary from this checkout. We used Go 1.27.4 in a disposable build
container with the verified modules cached. From the repository root, run
`go build -mod=readonly -o /tmp/dgraph ./dgraph`. See
[Building Dgraph](../../CONTRIBUTING.md#build-dgraph) for the project's build targets. Only
dependency downloads need network access.

For each workbook, start a fresh networkless environment with that binary on `PATH`, this checkout,
Bash and curl. From the checkout root, start Zero and Alpha in separate empty directories.

```sh
work=$(mktemp -d)
mkdir "$work/zero" "$work/alpha"
(cd "$work/zero" && exec dgraph zero --bindall=false --my=127.0.0.1:5080 \
  --replicas=1 --telemetry=reports=false) >"$work/zero.log" 2>&1 &
(cd "$work/alpha" && exec dgraph alpha --bindall=false --my=127.0.0.1:7080 \
  --zero=127.0.0.1:5080 --cache=size-mb=256 --telemetry=reports=false) >"$work/alpha.log" 2>&1 &
curl -q --noproxy '*' -fsS --retry 15 --retry-connrefused --retry-delay 1 \
  http://127.0.0.1:8080/health
```

Wait for `healthy`. Follow the workbook’s instructions from the checkout root. Discard the entire
environment when finished. For a first check, load the travel data and try question 1. Denmark and
Poland should appear together, with Ireland in a separate list.

## What you can reproduce

The
[Dgraph source baseline](https://github.com/dgraph-io/dgraph/commit/6c1f2b642395c6a7d61ac98668fa8d8585c33b55)
predates the GQL changes. This checkout includes the DQL workbooks, the
[isolated GQL tests](../../dgraph/cmd/alpha/gql/) and a [guide to the code](05-contribution.md). The
regular binary runs the DQL workbooks. Only the isolated tests serve GQL.

The two fixed HTTP mappings and the client that evaluates the [fifteen questions](03-examples.md)
run in separate tests. The moving-booking trial, performance benchmarks and earlier access checks
described in [the evidence](02-evidence.md) used other builds.
