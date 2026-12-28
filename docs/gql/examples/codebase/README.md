# Can we delete this function?

<!-- markdownlint-disable-file MD013 -->

The bookstore switched its checkout to a new pricing engine. You find `calculateDiscount` in
`legacy.go`. A teammate has already tried placing an order and says the old function never ran. Can
you delete it before the next release?

Trace the calls in [DQL](../../terminology.md), then compare your answers with the
[GQL questions](../../03-examples.md). All names, changes and test observations belong to a
fictional bookstore.

## What the team recorded

This is a [call graph](../../terminology.md). An arrow from one function to another means the first
can call the second. Here is the part your teammate checked.

```mermaid
flowchart LR
    orders["POST /orders"] -->|entry| createOrder
    createOrder --> totalCart
    createOrder --> reserveStock
    createOrder --> saveOrder
    totalCart --> addItem
    totalCart --> quotePrice
    quotePrice --> basePrice
    quotePrice --> roundCurrency
    calculateDiscount --> roundCurrency
```

Both pricing functions use the same rounding helper. Follow the arrows carefully. A shared helper
alone tells you nothing about who calls `calculateDiscount`.

The [data](../../../../dgraph/cmd/alpha/gql/bookstore/testdata/codebase.rdf) contains 105 nodes and
213 links. Treat the calls and eight HTTP entry points as complete for this exercise. The unique
names in `fn` are short display names, so their capitalization has no bearing on Go visibility. The
history contains twelve selected commits grouped by the release that first included each one. The
test records are partial.

```mermaid
flowchart LR
    Endpoint -->|entry| F[Function]
    F -->|calls| G[Function]
    F -->|definedIn| File -->|partOf| Package
    Release -->|includes| Commit
    Commit -->|author| Developer
    Commit -->|changed| F
    Test -->|covers| F
```

## Run the DQL

Use a fresh disposable [isolated instance](../../README.md#run-the-dql-examples) with one Alpha and
one Zero, no ACLs and no published ports. From the checkout root inside that environment, apply the
[schema](../../../../dgraph/cmd/alpha/gql/bookstore/testdata/schema.dql). Once you see
`"code":"Success"`, load the
[data](../../../../dgraph/cmd/alpha/gql/bookstore/testdata/codebase.rdf) **once**. A second mutation
creates duplicate nodes. Start fresh if the write times out.

```sh
alpha=http://127.0.0.1:8080
curl -q --noproxy '*' -fsS --max-time 30 "$alpha/alter" --data-binary @dgraph/cmd/alpha/gql/bookstore/testdata/schema.dql
```

```sh
curl -q --noproxy '*' -fsS --max-time 30 "$alpha/mutate?commitNow=true" \
  -H 'Content-Type: application/rdf' --data-binary @dgraph/cmd/alpha/gql/bookstore/testdata/codebase.rdf
```

After a successful load, save any **DQL** block below as `query.dql` and run it independently. Check
the JSON for `errors` even after HTTP success. Discard the instance when finished.

```sh
curl -q --noproxy '*' -fsS --max-time 15 "$alpha/query" \
  -H 'Content-Type: application/dql' --data-binary @query.dql
```

## 1. Where is the old function?

```dql
{
  target(func: eq(fn, "calculateDiscount")) {
    definedIn {
      file
      partOf { pkg }
      neighbours: ~definedIn { fn }
    }
  }
}
```

The **pricing** package contains `legacy.go`. Walking back from that file with `~definedIn` gives
both `calculateDiscount` and `applyCoupon`. Removing the whole file would remove both.

## 2. Who last changed it?

```dql
{
  history(func: eq(fn, "calculateDiscount")) {
    ~changed(orderdesc: revision) {
      revision
      author { developer }
      ~includes { version }
    }
  }
}
```

Commit IDs increase in time order. **Iris** changed the function in `c12` for release 1.2. The older
entries are `c09` (Mo), `c08` (Lina), `c02` (Mo) and `c01` (Lina). This file still gets attention.

## 3. Who calls it directly?

```dql
{
  target(func: eq(fn, "calculateDiscount")) {
    callers: ~calls(orderasc: fn) { fn }
  }
}
```

**applyCoupon and monthlyRevenue** both call it. There is no direct call from `createOrder`. Perhaps
the checkout trial was too narrow.

## 4. How far back do the calls go?

```dql
{
  upstream(func: eq(fn, "calculateDiscount")) @recurse(depth: 4, loop: false) {
    fn
    ~calls
  }
}
```

The query walks back three levels from `calculateDiscount` to its callers. Read the diagram from
left to right to follow each request.

```mermaid
flowchart LR
    previewOffer --> priceWithCoupon
    previewOffer --> renewalOffer
    priceWithCoupon --> applyCoupon
    renewalOffer --> applyCoupon
    applyCoupon --> calculateDiscount
    salesReport --> monthlyRevenue
    monthlyRevenue --> calculateDiscount
```

The two offer branches lead back to **the same previewOffer**. The reporting branch ends at
**salesReport** one level sooner.

## 5. Which endpoints can reach it?

```dql
{
  var(func: eq(fn, "calculateDiscount")) {
    direct as ~calls {
      second as ~calls { third as ~calls }
    }
  }
  handlers(func: uid(direct, second, third)) @cascade {
    fn
    ~entry { endpoint }
  }
}
```

Take the union of the three caller levels and keep functions with an incoming `entry`. **POST
/offers** calls `previewOffer` and **GET /reports** calls `salesReport`. Neither handler has
callers, so this search covers the full chain in this graph.

## 6. Can one request reach it in two ways?

```dql
{
  a as var(func: eq(fn, "previewOffer"))
  b as var(func: eq(fn, "calculateDiscount"))
  shortest(from: uid(a), to: uid(b), numpaths: 3) { calls }
  key(func: has(fn)) { uid fn }
}
```

Read the nested `calls` in each `_path_` entry using `key` to look up names. Both paths have **three
calls**. One goes through `priceWithCoupon` and the other through `renewalOffer`. Both then pass
through `applyCoupon`. These are possible paths. A particular request might take only one.

## 7. Would a search inside pricing find both callers?

```dql
{
  var(func: eq(fn, "calculateDiscount")) { callers as ~calls }
  files(func: uid(callers)) {
    fn
    definedIn { file partOf { pkg } }
  }
}
```

It would find `applyCoupon` in `pricing/legacy.go` and miss **monthlyRevenue in
reports/monthly.go**. That call crosses a package boundary.

## 8. Why limit the number of calls?

The catalog team says a search for related books sometimes leads straight back to where it started.
Ask whether a call from `relatedTitles` can return there in exactly two steps.

```dql
{
  start as var(func: eq(fn, "relatedTitles"))
  loop(func: uid(start)) @cascade {
    fn
    calls {
      fn
      calls @filter(uid(start)) { fn }
    }
  }
}
```

**relatedTitles → relatedAuthors → relatedTitles** is a cycle. The other branch through `loadBook`
drops out. This tells you the functions can call one another. It does not tell you whether a
particular search terminates.

## 9. Which tests reached the old function?

```dql
{
  tested(func: eq(fn, "calculateDiscount")) {
    ~covers { testName covers { fn } }
  }
}
```

**TestCoupon and TestPreview** both recorded `calculateDiscount` and `applyCoupon`. A `covers` link
means that a test ran a function at least once. It says nothing about the order of calls or which
results the test checked.

## 10. Which branches have no recorded coverage?

```dql
{
  var(func: eq(fn, "calculateDiscount")) {
    direct as ~calls {
      second as ~calls { third as ~calls }
    }
  }
  gaps(func: uid(direct, second, third), orderasc: fn)
    @filter(NOT has(~covers)) {
    fn
    definedIn { file }
  }
}
```

The records miss **monthlyRevenue and renewalOffer**. Even `TestReport` can run `salesReport`
without recording `monthlyRevenue`. Missing observations leave both branches open for investigation.

## 11. Who changed both pricing functions?

```dql
{
  var(func: eq(fn, "calculateDiscount")) {
    ~changed { oldTeam as author }
  }
  var(func: eq(fn, "quotePrice")) {
    ~changed { newTeam as author }
  }
  people(func: uid(oldTeam)) @filter(uid(newTeam)) { developer }
}
```

**Lina** is the only author in both sets. The
[commit sketch](../../03-examples.md#can-i-delete-the-old-function) narrows the question further. In
the data, Lina changed both functions together in `c08`.

## 12. What tends to change alongside the old function?

```dql
{
  target as var(func: eq(fn, "calculateDiscount")) {
    edits as ~changed { peers as changed }
  }
  var(func: uid(peers)) {
    together as count(~changed) @filter(uid(edits))
  }
  repeated(func: uid(peers), orderasc: fn)
    @filter(NOT uid(target) AND ge(val(together), 2)) {
    fn
    commits: val(together)
    ~changed @filter(uid(edits)) { revision }
  }
}
```

Count only commits that also touched `calculateDiscount`. **applyCoupon** appears twice (`c08`,
`c12`) and **monthlyRevenue** twice (`c02`, `c09`). The repeated edits corroborate the two direct
calls. Co-editing alone would not prove a call.

## 13. Which handler uses both pricing systems?

```dql
{
  var(func: eq(fn, "calculateDiscount")) {
    ~calls { ~calls { oldHandlers as ~calls } }
  }
  var(func: eq(fn, "quotePrice")) { quotes as ~calls }
  mixed(func: uid(oldHandlers)) @filter(uid(quotes)) {
    fn
    ~entry { endpoint }
  }
}
```

Here we test a specific shape from the offer diagram, **three steps to the old price and one to the
new price**. Only `previewOffer` matches. The checkout’s migration tells us very little about the
offer screen.

## 14. Can the old function go?

```dql
{
  var(func: eq(fn, "calculateDiscount")) {
    one as ~calls {
      two as ~calls { three as ~calls }
    }
  }
  var(func: uid(one, two, three)) { affected as ~entry }
  review(func: uid(affected), orderasc: endpoint) { endpoint }
  other(func: has(endpoint)) @filter(NOT uid(affected)) {
    total: count(uid)
  }
}
```

**Keep it for now.** Two of eight endpoints still reach the function. Before deleting it, check the
renewal discount on **POST /offers** and reconcile a discounted sale with the monthly total on **GET
/reports**. The other six endpoints include your teammate’s checkout. The trial succeeded because it
missed both affected entry points.

In a real review, check how the call graph was collected and look for missing entry points such as
scheduled jobs. This exercise establishes reachability in the supplied data. It cannot establish
that a replacement computes the right price.

## Verification

Using the [regular Dgraph build](../../README.md#run-the-dql-examples) in an isolated container, we
checked all fourteen DQL answers against the bookstore data, including the two paths from one
handler and the six endpoints outside the affected set.
