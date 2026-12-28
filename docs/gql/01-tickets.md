# 1. Can the ferry clerk trust the ticket list?

<!-- markdownlint-disable-file MD013 -->

Jo books a seat on the morning ferry F1 and another on the afternoon ferry F2. Sam books F2 as well.
The clerk needs to print one boarding card per booking. How many times should the printer see F2?

## Try it on paper

Each arrow below records one passenger booking one sailing. Cover the last column and write down the
sailing at the end of each arrow.

| Passenger | Bookings         | What the printer needs |
| --------- | ---------------- | ---------------------- |
| Jo        | Jo → F1, Jo → F2 | F1, F2                 |
| Sam       | Sam → F2         | F2                     |

**The printer needs F1 once and F2 twice.** A timetable of distinct sailings would leave one
passenger without a boarding card. The order of the three cards makes no difference.

Now move Jo’s morning booking to Sam and try again. The printer gets exactly the same list. How
could a test catch the mistake?

## Check the passenger first

Dgraph’s existing query language, DQL, can fetch passengers and their linked sailings in one read.
The GQL test uses those links to answer two questions. Does each passenger have the right tickets?
Does the printer get one row for every booking?

[`ProcessGraph`](../../query/query.go) keeps destinations for each starting point and also combines
destinations across starting points. The [output code](../../query/outputnode.go) can visit each
passenger’s sailings separately. That lets the test check the pairs before reducing the answer to
one column.

The clerk’s account returned all three pairs. In a copy of the result, moving the morning ticket
from Jo to Sam left the sailing counts unchanged. The passenger check caught the swap. In another
copy, removing one F2 from the printed list failed the count check.

## When does an empty list mean no bookings?

Give Jo and Sam just the two afternoon bookings. A visitor who could see passengers but lacked
permission to read bookings saw Jo and Sam with no booking fields. The authorized clerk saw the same
shape of answer when nobody had booked.

That ambiguity changed the design. In the GQL experiment the server checks access to the required
data and permission to disclose identifiers before returning a list. A visitor gets **HTTP 403**
with no table, even on an empty ferry. An authorized reader with no bookings gets **HTTP 200** with
one column and zero rows.

## Choose a consistent view

In Dgraph, **Alpha** stores the bookings and runs the query. **Zero** coordinates the cluster and
supplies a timestamp that identifies a consistent view of the data, called a **snapshot**.

What happens if the clerk cancels a request while Alpha is waiting for a timestamp? An earlier
version asked Zero for a new timestamp on every read. A test deliberately held a lock for 1.25
seconds after cancellation. Zero’s handler missed the one-second limit in all three runs.

For a fixed timetable, setup waits for the last write to reach Alpha, then verifies a snapshot that
includes it. Alpha runs a fresh DQL query at that snapshot under each reader’s permissions. Once a
clerk’s loss of access took effect, that clerk could no longer get the list. A colleague could still
print all three tickets.

The GQL demo checks the pairs against the bookings verified during setup, then returns one sailing
reference per match. The clerk got F1, F2, F2. This model records whether a passenger booked a
sailing. Two separately numbered tickets for Jo on F2 would need a way to tell them apart.

## What if the timetable changes?

In an earlier experiment, Jo and Sam moved together from F2 to F1. A print request queued during the
move returned F1 twice. A rapid move back caused both print requests for that move to time out. The
clerk had to wait for verification and ask again.

Several clerks can also slow each other down. The experimental handler served one request at a time.
With eight clerks asking for lists of 1,000 passengers on one sailing, GQL delivered about 54% as
many lists per second as DQL. The comparison included the cost of getting each answer ready to
print. The walkthrough uses a small, fixed timetable.

## Check the ticket desk

Start with [`TestFerryProjection`](../../dgraph/cmd/alpha/gql/ferry/projection_test.go). It switches
Jo’s and Sam’s sailings, then checks two bookings for the same sailing. Follow
[`FromDQL`](../../dgraph/cmd/alpha/gql/internal/projection/projection.go) to see where the code
compares each passenger’s bookings before producing the output column.

For the access check, compare [`TestFerryReadPolicy`](../../worker/gql_acl_test.go) with the
[live walkthrough](../../gql/README.md). The first checks the two grants together. The walkthrough
lets you compare the visitor’s refusal with the clerk’s empty list. The earlier tests with changing
bookings and multiple clerks used a different build.

Next, [try the same idea on a delivery route](02-evidence.md).
