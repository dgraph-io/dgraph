# 4. What would it take to cancel one ticket?

<!-- markdownlint-disable-file MD013 -->

Jo buys two numbered tickets for the same crossing and cancels one. The clerk should still find the
other. Today’s fixture records one link from a passenger to a sailing. Both tickets would have the
same endpoints, so counting links cannot answer this question.

**The fixed read returns one row per passenger–sailing pair.** Jo and Sam can each have a ticket for
F2 because they are different passengers. Giving Jo two tickets on F2 requires a way to identify
each ticket separately.

## What the examples leave open

| User question                                              | Evidence so far                                                                                                                                                               | Next check                                                                                                                                          |
| ---------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------- |
| Can I cancel just ticket 17?                               | Two different passengers can each book F2. Setup rejects repeated entries for one passenger and sailing.                                                                      | Resolve the identity rules for parallel edges. Check that canceling ticket 17 leaves ticket 18 and its properties intact.                           |
| If a shop has no observation, can I still see the country? | The travel query keeps Norway and returns two missing shop values.                                                                                                            | Compare absence, an empty string and explicit values under selection, filtering and ordering. Establish what the standard requires.                 |
| Which ride avoids bridge B?                                | The [GQL ride](03-examples.md#which-way-should-i-ride) and the [DQL exercise](examples/city/README.md#9-which-way-should-you-ride-today) agree on the two routes via A and C. | Check how to handle two distinct roads with the same endpoints. The sample represents one road per directed pair.                                   |
| How many countries use EUR?                                | The GQL and [DQL counts](examples/europe/README.md#5-how-many-countries-point-to-the-same-euro) agree on 5, 3, 2 and 1.                                                       | Try several shops per country. Counting observations and counting distinct countries can give different answers.                                    |
| Can I print immediately after moving a booking?            | Print requests timed out during a change of sailing. The current read assumes fixed data.                                                                                     | Define visibility after commit, rollback and cancellation with two readers, two tenants and a concurrent writer. Test access changes independently. |

## What would establish ISO conformance?

Our goal is for Dgraph to conform fully to
[ISO/IEC 39075:2024](https://www.iso.org/standard/76120.html), including
[Technical Corrigendum 1](https://webstore.iec.ch/en/publication/115503). We built a working
prototype using publicly available descriptions, previews and examples, then tested it against
Dgraph. To settle questions such as what makes Jo’s two tickets distinct, we need authorized access
to the full corrected standard and its applicable references. Using ISO content with AI tools, even
in a prompt, also requires [ISO’s express written permission](https://www.iso.org/copyright.html).
With the necessary access, we could distinguish required behavior from optional features and
permitted choices, then check each applicable rule against independent examples and counterexamples.
The fifteen working queries show what the prototype can do today. They establish neither conformance
nor a percentage of the standard covered.

## Operational questions for later

The [short exercises](02-evidence.md) leave several questions about sustained service unanswered.
How much does the read affect a single DQL client on a stable, dedicated system? Why did memory use
rise slightly across repeated batches? Which task was still running after cancellation in one
earlier GQL experiment? Those observations came from earlier builds.

An application endpoint would also need limits on resource use, a way to recover after interruptions
and clear rules for starting, updating and stopping the service. The current read runs only in an
isolated test.

[Return to the reading guide](README.md).
