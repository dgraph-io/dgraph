# 2. Two stops on Cedar Lane

<!-- markdownlint-disable-file MD013 -->

A driver has one parcel for the library and one for the clinic. Both addresses are on Cedar Lane.
Returning the street once would hide a delivery. Could the same operation that preserved
[both afternoon tickets](01-tickets.md) also preserve both stops?

## Change the data and predict the answer

Choose one of two **mappings** during setup. A mapping specifies where a read starts, which link to
follow and what it should find. For the clerk, follow a booking from a passenger to a sailing. For
the driver, follow a street link from an address to a street.

The delivery example has a trap. Read down the middle column, keeping the destination only if it is
a street.

| Start   | Destination | Include it?                       |
| ------- | ----------- | --------------------------------- |
| Library | Cedar Lane  | Yes                               |
| Clinic  | Cedar Lane  | Yes                               |
| Library | Depot       | No. The depot is another address. |

The extra link checks that the reader looks at the destination’s type. A program that simply counts
links would predict three stops. A program that collects distinct streets would predict one.

The two deployments produced the following results. The server returned references to records. The
test checked those references against the data it had loaded, then printed familiar names. The order
can vary.

| Request                                           | Ferry            | Street                      |
| ------------------------------------------------- | ---------------- | --------------------------- |
| Read before loading links                         | `s = []`         | `s = []`                    |
| Read after loading links                          | `s = [F1 F2 F2]` | `s = [CedarLane CedarLane]` |
| Read as a visitor without permission for the link | 403, no table    | 403, no table               |
| Ask for the other mapping                         | 400, unsupported | 400, unsupported            |

The driver can count two stops. Planning a route would also require the addresses and the roads
between them.

## When are the deliveries visible?

Both examples initially passed the empty check but failed during setup after the links were added.
Both passed once the loader checked that a fresh read included the last write before verifying the
snapshot. A delay in applying the write could explain the failure. The original runs did not
establish its cause.

A repeat run from an empty cache reproduced both results in the same environment. Each mapping ran
in a fresh container with one Alpha, one Zero, access checks and fixed data.

## Would the harbor office notice?

While the GQL route sat idle, the operator looked up a beacon using Dgraph’s existing DQL and
GraphQL interfaces. The comparison with an earlier build allowed up to 10% more time at the 95th
percentile, the point by which 95 of 100 requests finish, and required at least 90% of the original
reads per second.

The single GraphQL client met both limits. With a fresh control for each pair of trials, eight
clients of either API met them too. **The single-client DQL comparison remained inconclusive.** Even
the earlier build varied too much to judge the effect.

In a separate diagnostic run, a clerk canceled while a worker was busy. The task ended and the desk
was free within one second. Longer runs finished each batch with no pending queries, yet small
increases in retained memory remained unexplained. That leaves continuous operation unverified.

## What happens after an interruption?

During a controlled outage, the desk could still print all 1,000 tickets from a verified snapshot.
Starting a new snapshot while Zero was down failed. Even when Zero returned, the route stayed closed
until pending work ended and setup verified a fresh view.

If a run is interrupted, discard the environment and start fresh. Compare the names and repetitions
across runs. Identifiers can change.

## What can I run today?

The HTTP walkthrough serves **one read with two fixed mappings**. It rejects all
[fifteen larger questions](03-examples.md). A separate
[Go test client](../../dgraph/cmd/alpha/gql/ferry/examples_test.go) now runs all fifteen on records
read from Dgraph. A regular Dgraph server has no GQL endpoint.

An earlier experiment answered ten of the questions and recorded 242 expected access refusals. It
left four path questions and the currency counts untested. One query remained pending after
cancellation. That check passed on repeat and the cause remains unknown. Those access and
cancellation observations apply only to the earlier experiment.

## Repeat the checks

Run the [walkthrough](../../gql/README.md) once. It exercises both mappings and all fifteen
questions. Compare the output with the table above. In
[`walkthroughFor`](../../dgraph/cmd/alpha/gql/ferry/walk_test.go), follow the two deliveries to
Cedar Lane and then look for the extra link to Depot in `runFerryWalkthrough`. The same file
contains `walkthrough.checkReaders`, which verifies the answers and refusals.

The [additional checks](../../gql/README.md#other-checks-for-maintainers) include
[`TestFerryDemo`](../../dgraph/cmd/alpha/gql/ferry/run_test.go) for the Zero outage and
[`TestFerryClients`](../../dgraph/cmd/alpha/gql/ferry/cluster_test.go) for existing DQL and GraphQL
clients. The timing and memory measurements above came from separate experiments.

Next, explore [the fifteen questions](03-examples.md) or read [what remains open](04-follow-up.md).
