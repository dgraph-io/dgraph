# From the ticket counter to the code

Suppose the library gets its parcel but the clinic does not. Did the query lose the second stop, or
did the driver ask for a list of distinct streets? Check each address and its street before counting
the rows. A single Cedar Lane entry can hide a missing parcel.

You can [try both examples](../../gql/README.md) in this checkout. Only the isolated test serves
GQL. The [research overview](README.md#what-you-can-reproduce) distinguishes these tests from
earlier experiments.

## Follow one request

1. **Verify the graph.** The test creates a small, trusted dataset with the normal Dgraph write
   interface. Alpha waits for the last write to reach local storage. An administrator checks the
   schema, inventory and expected pairs, then holds the view fixed. No other writer may change the
   data or schema.
2. **Check the reader.** The test signs in as an ordinary reader. Alpha checks the tenant and
   whether the operator allows this reader to see identifiers before reading the statement.
3. **Check the question.** A small parser checks the shape, names and direction of one arrow. The
   destination variable determines the output heading. The server chooses the DQL fields.
4. **Read the graph.** Each read requires permission for the type field and the selected link. If
   Alpha cannot establish that it serves those fields locally, the read fails. Otherwise the reader
   could mistake missing data for an empty street.
5. **Verify the answer.** Compare the clinic’s and library’s own destinations with the verified
   pairs. Only then discard the starting addresses. Two rows with the same street identifier
   survive. The driver can count two deliveries, although the street column alone cannot tell them
   which door to visit.

## Which test catches the mistake?

The GQL statements and expected rows live in Go. Each of the three larger examples embeds its schema
and sample data from `testdata`. Pick a symptom below to find the check that exercises it.

| Example                      | What could go wrong?                                                    | Where to check                                                                                                                                                                                                                           |
| ---------------------------- | ----------------------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Limit the read               | A missing tablet or grant could leave the clerk with a misleading list. | [`TestReadScope`](../../gql/task_test.go), [`TestFerryTabletLoss`](../../worker/gql_test.go) and [`TestFerryReadPolicy`](../../worker/gql_acl_test.go)                                                                                   |
| Verify each ticket           | A correct total can hide a ticket assigned to the wrong passenger.      | [`ReadGQL`](../../edgraph/gql.go), [`ferrySnapshot.project`](../../dgraph/cmd/alpha/gql/ferry/http_test.go) and [`TestFerryProjection`](../../dgraph/cmd/alpha/gql/ferry/projection_test.go)                                             |
| Deliver both parcels         | Returning a street only once would lose one stop.                       | [`TestFerryWalkthrough`](../../dgraph/cmd/alpha/gql/ferry/run_test.go)                                                                                                                                                                   |
| Check three other graphs     | A single link answers only part of a larger question.                   | [`TestOfficeRoads`](../../dgraph/cmd/alpha/gql/city/projection_test.go), [`TestGroupMemberships`](../../dgraph/cmd/alpha/gql/europe/projection_test.go) and [`TestDirectCalls`](../../dgraph/cmd/alpha/gql/bookstore/projection_test.go) |
| Answer all fifteen questions | A rider needs every turn to tell whether a route crosses B.             | [`TestGQLExamples`](../../dgraph/cmd/alpha/gql/ferry/examples_test.go), the [parser](../../dgraph/cmd/alpha/gql/internal/guide/parse.go) and [`Graph.Run`](../../dgraph/cmd/alpha/gql/internal/guide/run.go)                             |
| Reproduce the results        | A shared server or leftover data could change the answer.               | [Build and run the walkthrough](../../gql/README.md) in separate offline containers.                                                                                                                                                     |

## What the tests cover

The [fixed read](02-evidence.md#what-can-i-run-today) supports two mappings. The parser and handler
live in Go test files behind the build tag `gql_experiment`. Both mappings wait for local
application of the final write through the same setup function. The ordinary build retains small
hooks for routing, access and diagnostics. `TestFerryClients` exercises existing DQL and GraphQL
clients with and without the experimental code.

The tests load small parts of three graphs as bookings. Three roads lead to Office. Four European
countries contribute six memberships. Two functions call `applyCoupon`. Each check preserves
repeated destinations and runs with the links loaded in both orders. These checks cannot find a
complete bike route, infer a shop’s payment policy or trace a chain of function calls.

For the [fifteen complete questions](03-examples.md), each package provides its own `Guide` with the
full graph, a fixed DQL selection and expected rows. The test client checks the reader’s selection
against the administrator’s inventory before it evaluates any GQL on the reader’s records. It reuses
that data for the remaining questions on the same graph. This exercise assumes stable permissions
and data throughout.

Try following one error through the [mutation tests](../../systest/gql/).
[`TestBridgeAccessMutation`](../../systest/gql/city/mutation_test.go) disables the road filter.
[`TestBridgeDetour`](../../dgraph/cmd/alpha/gql/city/guide_test.go) must then fail because a
forbidden shortcut appears in the results. The HTTP walkthrough still checks that both fixed
mappings refuse all fifteen questions.

The fixed read is suitable for a short developer exercise. Setup scans the trusted inventory before
checking its size. A public endpoint would need its own resource controls and operational review. A
clerk printing from changing bookings still needs the [follow-up work](04-follow-up.md).

[Return to the reading guide](README.md).
