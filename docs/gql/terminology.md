# A glossary for the ticket desk

<!-- markdownlint-disable-file MD013 -->

A booking links a passenger to a sailing. These terms help explain what happens between asking for
tickets and printing them.

## Reading a graph

| Term          | Meaning                                                    | What you can check                                                                        |
| ------------- | ---------------------------------------------------------- | ----------------------------------------------------------------------------------------- |
| Node and type | A record and the kind of thing it represents.              | The library and clinic are addresses. Cedar Lane is a street.                             |
| Edge or link  | A directed connection between two records.                 | Jo → F2 and Sam → F2 are different bookings.                                              |
| Predicate     | A Dgraph field name. A field can point to another record.  | The clerk needs permission to read `booked` as well as the type field.                    |
| Facet         | A value attached to a particular link.                     | The road from Home to Station takes two minutes. The next road can have a different time. |
| Path          | A sequence of connected steps.                             | Two eight-minute rides can share a destination but cross different bridges.               |
| Call graph    | A map of which functions can call which others.            | A change to the discount function can affect a monthly report as well as checkout.        |
| UID           | Dgraph’s identifier for a record in a particular database. | The test prints F2 after checking its ID. A new database may assign F2 another ID.        |

## Asking the question

| Term                   | Meaning                                                                                                | What you can check                                                                                                                                                  |
| ---------------------- | ------------------------------------------------------------------------------------------------------ | ------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| DQL                    | Dgraph’s native query language.                                                                        | A travel app can look up the currency of every country in the [sample](examples/europe/README.md).                                                                  |
| GraphQL                | A separate API in which an application asks for fields defined by its schema.                          | A harbor operator can rename a beacon and see the change through DQL.                                                                                               |
| GQL                    | Graph Query Language. Our goal is to support GQL in Dgraph, ultimately conforming to the ISO standard. | With B closed, a cyclist can [compare two rides](03-examples.md#which-way-should-i-ride). Crossing A takes eight minutes door to door. Taking C adds three minutes. |
| Mapping                | The correspondence between the pattern and the stored data.                                            | The address example follows `on_street`. Typing the ticket query cannot switch a running deployment.                                                                |
| Binding and projection | A variable names a matched record. Projection selects what appears in the result.                      | Check the passenger and the sailing together, then return only the sailing column `s`.                                                                              |
| Missing value          | No observation for a field in this result.                                                             | An unknown shop policy in Norway leaves the country visible. A refusal to read shop data must withhold the whole answer.                                            |

## Running the exercise

| Term                                   | Meaning                                                                                           | What you can check                                                                                                   |
| -------------------------------------- | ------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------- |
| [Alpha](../../dgraph/cmd/alpha/run.go) | Dgraph’s data server.                                                                             | Alpha checks who requested the ticket list, reads the bookings and returns rows.                                     |
| [Zero](../../dgraph/cmd/zero/run.go)   | Dgraph’s cluster coordinator. It assigns timestamps and tracks which group serves each predicate. | With Zero unavailable, the clerk can still read the verified timetable in this test. Setting up a new one must wait. |
| Snapshot                               | A consistent view of data at one timestamp.                                                       | Jo’s later cancellation would need a new view. Rechecking permission alone cannot update the timetable.              |
| Tablet                                 | The data for one predicate assigned to a group of Alphas.                                         | If this Alpha cannot establish that it serves the bookings, the clerk must see a failure.                            |
| Tenant and access control list (ACL)   | A tenant has its own namespace. ACL rules govern which fields a reader can use.                   | Two companies can each have a user named `desk`. The other company’s token must never print this company’s tickets.  |
| Build tag                              | A Go option that selects files to compile.                                                        | `gql_experiment` lets a developer run the isolated checks. Only a test mounts the HTTP handler.                      |

[Back to the reading guide](README.md)
