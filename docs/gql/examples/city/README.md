# The bridge is closed

<!-- markdownlint-disable-file MD013 -->

It’s 08:50. You have ten minutes to cycle to work. The sign at the end of your street says Bridge B
is closed. Your phone suggests a detour past the café. Will that get you to the office by nine?

Use twelve [DQL](../../terminology.md) queries to check the map before setting off. The
[GQL experiments](../../03-examples.md) revisit the same trip, starting with the first turn.

## Read the map

Each arrow is a directed `road`. The numbers are minutes, including on the return journey. A two-way
street has two arrows in the data. The tunnel takes motor traffic only. The map shows the usual
morning before any closures.

```mermaid
flowchart LR
    Home -->|2| Station
    Station -->|A · 2| Museum
    Museum -->|4| Office
    Station -->|Tunnel · 1| Harbour
    Home -->|1| Park
    Park -->|1| Market
    Park -->|2| Cafe
    Cafe -->|1| Market
    Market -->|B · 2| Square
    Square -->|2| Office
    Home <-->|3| School
    School <-->|1| Library
    Library <-->|C · 4| Hospital
    Hospital <-->|1| Harbour
    Harbour <-->|2| Office
```

The full fictional town has **50 places and 102 directed roads**. Park, Museum, Square and Hospital
each have a loop of nine extra stops with a single way into the main network. A trip through any of
those loops would revisit its entrance. A short road leads from Harbour to Pier and back. Island has
no road at all.

Each road carries `minutes`, `metres` and a `bike` flag as [facets](../../terminology.md). River
crossings also carry `crossing`. Travel times are fixed. We simulate closures by filtering the roads
in a query, so you can replay the morning without changing the map.

## Run the DQL

Use a fresh disposable [isolated instance](../../README.md#run-the-dql-examples) with one Alpha and
one Zero, no ACLs and no published ports. From the checkout root inside that environment, apply the
[schema](../../../../dgraph/cmd/alpha/gql/city/testdata/schema.dql). Once you see
`"code":"Success"`, load the [data](../../../../dgraph/cmd/alpha/gql/city/testdata/city.rdf)
**once**. A second mutation creates duplicate nodes. Start fresh if the write times out.

```sh
alpha=http://127.0.0.1:8080
curl -q --noproxy '*' -fsS --max-time 30 "$alpha/alter" --data-binary @dgraph/cmd/alpha/gql/city/testdata/schema.dql
```

```sh
curl -q --noproxy '*' -fsS --max-time 30 "$alpha/mutate?commitNow=true" \
  -H 'Content-Type: application/rdf' --data-binary @dgraph/cmd/alpha/gql/city/testdata/city.rdf
```

After a successful load, save any **DQL** block below as `query.dql` and run it independently. Check
the JSON for `errors` even after HTTP success. Discard the instance when finished.

```sh
curl -q --noproxy '*' -fsS --max-time 15 "$alpha/query" \
  -H 'Content-Type: application/dql' --data-binary @query.dql
```

## 1. Which way can you leave home?

```dql
{
  start(func: eq(place, "Home")) {
    road(orderasc: place) @facets(minutes) { place }
  }
}
```

You can reach **Park in one minute, School in three or Station in two**. The results are
alphabetical.

## 2. Where can you get in two moves?

```dql
{
  nearby(func: eq(place, "Home")) @recurse(depth: 3, loop: false) {
    place
    road
  }
}
```

Read three levels of place names, starting with Home. From Park you can already see **Orchard and
Stadium**, the ends of the park loop, alongside Cafe and Market. Station leads to Museum or Harbour.
School leads to Library or back Home.

## 3. Which streets lead into the office?

```dql
{
  finish(func: eq(place, "Office")) {
    arrivals: ~road { place }
    departures: road { place }
  }
}
```

Read `~road` backwards to find **Harbour, Museum and Square**. Only Harbour also appears under
departures. Reversing a lookup does not give you permission to ride the other way.

## 4. Where can you cross the river?

```dql
{
  crossings(func: has(place)) @cascade {
    place
    road @facets(eq(crossing, "A") OR eq(crossing, "B") OR
                 eq(crossing, "C") OR eq(crossing, "Tunnel"))
         @facets(crossing, bike) { place }
  }
}
```

`@cascade` drops places with no matching road. There are **five directed crossings**. A runs from
Station to Museum, B from Market to Square and C runs both ways between Library and Hospital.
Station also has the tunnel to Harbour, with `bike=false`.

## 5. Which trip covers the least ground?

```dql
{
  a as var(func: eq(place, "Home"))
  b as var(func: eq(place, "Office"))
  path as shortest(from: uid(a), to: uid(b)) {
    road @facets(metres)
  }
  key(func: uid(path)) { uid place }
}
```

Read the nested `road` entries in `_path_` in order. Match their identifiers against `key`, which is
a lookup table and has no travel order. The sum in `_weight_` is **900 metres** via Station and
Museum. The three legs measure 300, 400 and 200 metres.

## 6. Is that also the fastest trip?

```dql
{
  a as var(func: eq(place, "Home"))
  b as var(func: eq(place, "Office"))
  path as shortest(from: uid(a), to: uid(b)) {
    road @facets(minutes)
  }
  key(func: uid(path)) { uid place }
}
```

**Five minutes** via Station and Harbour beats eight via Museum. That one-minute edge to Harbour is
the tunnel. The route planner has forgotten your bicycle.

## 7. What are the cycling options before the closure?

```dql
{
  a as var(func: eq(place, "Home"))
  b as var(func: eq(place, "Office"))
  shortest(from: uid(a), to: uid(b), numpaths: 5) {
    road @facets(eq(bike, true)) @facets(minutes)
  }
  key(func: has(place)) { uid place }
}
```

For multiple routes, look up all places because a path variable only gives the nodes of the first
route here. Ask for up to five routes. There are **four** without repeated places. You can check the
totals on the map. The two eight-minute rides can appear in either order.

| Between Home and Office               | Bridge | Minutes |
| ------------------------------------- | ------ | ------: |
| Park → Market → Square                | B      |       6 |
| Park → Cafe → Market → Square         | B      |       8 |
| Station → Museum                      | A      |       8 |
| School → Library → Hospital → Harbour | C      |      11 |

## 8. Does the café detour avoid Bridge B?

```dql
{
  detour(func: eq(place, "Cafe")) {
    road { place road @facets(crossing) { place } }
  }
}
```

Cafe has one exit to Market, and Market has one exit to Square. **Both rides through Park depend on
B.** An extra stop gives you a different path to the same closed bridge.

## 9. Which way should you ride today?

```dql
{
  a as var(func: eq(place, "Home"))
  b as var(func: eq(place, "Office"))
  shortest(from: uid(a), to: uid(b), numpaths: 4) {
    road @facets(eq(bike, true) AND NOT eq(crossing, "B")) @facets(minutes)
  }
  key(func: has(place)) { uid place }
}
```

**Take Bridge A.** Station and Museum get you there at **08:58**. The only other ride, over C,
arrives at 09:01.

## 10. What if A also closes?

```dql
{
  a as var(func: eq(place, "Home"))
  b as var(func: eq(place, "Office"))
  shortest(from: uid(a), to: uid(b), numpaths: 4) {
    road @facets(eq(bike, true) AND NOT (eq(crossing, "A") OR eq(crossing, "B")))
         @facets(minutes)
  }
  key(func: has(place)) { uid place }
}
```

Only **Bridge C** remains. You can still reach the office, one minute late. Can you reach every stop
across the river?

## 11. Can you still reach the gallery?

```dql
{
  a as var(func: eq(place, "Home"))
  b as var(func: eq(place, "Gallery"))
  path as shortest(from: uid(a), to: uid(b)) {
    road @facets(eq(bike, true) AND NOT (eq(crossing, "A") OR eq(crossing, "B")))
         @facets(minutes)
  }
  reachable(func: uid(path)) { place }
}
```

Expect `"reachable":[]`. Gallery is on the Museum loop. From Home the only way in uses A, because
Museum → Office is one-way. Remove the closure condition and the trip takes **five minutes**. Try
Island instead of Gallery and even the open map gives no route.

## 12. Can you ride home the same way?

```dql
{
  a as var(func: eq(place, "Office"))
  b as var(func: eq(place, "Home"))
  path as shortest(from: uid(a), to: uid(b)) {
    road @facets(eq(bike, true)) @facets(minutes)
  }
  key(func: uid(path)) { uid place }
}
```

Even after both bridges reopen you have to return via **Harbour → Hospital → Library → School**.
Allow eleven minutes. If C closes after you arrive, you can’t cycle home, even with A and B open.

## Verification

Using the [regular Dgraph build](../../README.md#run-the-dql-examples) in an isolated container, we
checked all twelve DQL answers against the directed roads, including the tie, both closures and the
empty result.
