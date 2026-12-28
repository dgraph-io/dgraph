# 3. How far can one link take us?

<!-- markdownlint-disable-file MD013 -->

A street name tells a driver where two parcels belong. A cyclist needs every turn between home and
work. Following the last road into the office cannot tell the cyclist whether an earlier bridge is
closed.

You leave Home at 08:50 and need to be at the office by 09:00. Bridge B is closed. **Take the route
through Station and Museum.** You cross A and arrive at 08:58. The other bicycle route crosses C and
takes eleven minutes. It will get you there, but you’ll be a minute late.

[Run the fifteen questions](../../gql/README.md#run-the-examples) to see the routes, country
comparisons and bookstore calls below. Each row gives the name of the full GQL statement in Go and
the answer checked on the sample graph. The three workbooks also include **31 DQL queries** you can
run separately on the same data.

## Which currency should I bring?

[Explore nine European countries](examples/europe/README.md). The sample separates the currency a
country uses from the money a particular shop will take. A Swiss shop in the example will accept a
euro note and give change in francs. For Norway there is no shop observation. Removing the Norwegian
row would hide a gap in our knowledge. Treating the gap as a refusal would invent an answer.

| Question                                                                      | GQL result                                                                                                                                                         | Go constant    |
| ----------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------ | -------------- |
| Which EU countries in Schengen use another currency?                          | Denmark · DKK and Poland · PLN                                                                                                                                     | `cashQuery`    |
| Which EU country uses euros outside Schengen?                                 | Ireland                                                                                                                                                            | `outsideQuery` |
| Which Schengen shops outside the EU take euros?                               | Norway · NOK · missing · missing and Switzerland · CHF · EUR · CHF                                                                                                 | `shopQuery`    |
| Why use euros outside the euro area?                                          | Andorra by agreement and Montenegro in practice                                                                                                                    | `basisQuery`   |
| Who shares Switzerland’s Schengen membership and Andorra’s domestic currency? | France and Germany                                                                                                                                                 | `clueQuery`    |
| How often do countries point to the same currency?                            | Five countries use EUR domestically. Three of those are in the euro area and two of the three also belong to Schengen. One country has a shop observation for EUR. | `euroCounts`   |

## Which way should I ride?

[Follow the map](examples/city/README.md). If a road has no crossing label, it may still be part of
a valid route. Excluding every road without a label would leave the cyclist stranded before reaching
the river.

| Question                                  | GQL result                                                                                                               | Go constant     |
| ----------------------------------------- | ------------------------------------------------------------------------------------------------------------------------ | --------------- |
| Which roads leave Home?                   | Park in 1 minute, School in 3 and Station in 2                                                                           | `firstTurn`     |
| Can I cross C in both directions?         | Yes. You can ride from Library to Hospital and back.                                                                     | `crossingQuery` |
| How many cycling routes reach the office? | Four rides of 6, 8, 8 and 11 minutes. The two eight-minute rides cross different bridges.                                | `bikeRoutes`    |
| Which routes avoid B?                     | Two rides. Follow Home → Station → Museum → Office via A or Home → School → Library → Hospital → Harbour → Office via C. | `bridgeClosure` |

## Can I delete the old function?

[Walk through a bookstore’s code](examples/codebase/README.md). A checkout trial never reaches the
old discount function. A report still calls it. A developer deleting it after testing checkout alone
could break the reporting screen the next morning.

| Question                                     | GQL result                                                                                                              | Go constant       |
| -------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------- | ----------------- |
| Who calls `calculateDiscount` directly?      | `applyCoupon` and `monthlyRevenue`                                                                                      | `directCallers`   |
| Which requests reach it?                     | Two paths from `POST /offers`, via `priceWithCoupon` and `renewalOffer`. One from `GET /reports`, via `monthlyRevenue`. | `discountPaths`   |
| Which function leads back to its caller?     | `relatedAuthors`                                                                                                        | `cycleQuery`      |
| Which callers lack recorded test coverage?   | `monthlyRevenue` and `renewalOffer`                                                                                     | `untestedCallers` |
| Which commit changed both pricing functions? | `c08` in the fictional history. An author appearing in both file histories would be weaker evidence.                    | `changeQuery`     |

## Find the queries and the checks

Open [Europe](../../dgraph/cmd/alpha/gql/europe/example.go),
[city](../../dgraph/cmd/alpha/gql/city/example.go) or
[bookstore](../../dgraph/cmd/alpha/gql/bookstore/example.go) and look up a constant from the tables.
In the same directory, `Guide` in `guide.go` pairs each statement with its expected columns and
rows.

[`TestGQLExamples`](../../dgraph/cmd/alpha/gql/ferry/examples_test.go) loads each graph in a fresh
Dgraph namespace. Alpha returns the records selected by a fixed DQL query for a reader with access
to the relevant fields. The [Go test client](../../dgraph/cmd/alpha/gql/internal/guide/run.go)
evaluates the GQL statement on those records. For the rides, it displays each stop in order and adds
the road times. Unless the statement requests an order, compare the rows in any order and keep
repetitions.

The HTTP walkthrough serves a different purpose.
[`TestFerryWalkthrough`](../../dgraph/cmd/alpha/gql/ferry/run_test.go) checks that the two fixed
mappings reject all fifteen statements before dispatch. Returning just the roads into Office could
send someone over a closed bridge.

For the original pattern notation reference, see
[GQL Essentials, chapter 7](https://gql.fyi/07-patterns-and-matching.html) by Dominik Tomaszuk
([CC BY 4.0](https://repozytorium.uwb.edu.pl/jspui/handle/11320/21448), consulted 27 December 2026).
The examples use our own graphs and expectations.

Next, [what would a broader implementation have to prove?](04-follow-up.md)
