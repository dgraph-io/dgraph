# Where can I spend these euros?

<!-- markdownlint-disable-file MD013 -->

You leave France with euros in your pocket. A shop in Switzerland takes a euro note and hands you
Swiss francs in change. In Andorra you pay in euros again. Should a map of the euro area highlight
all three countries? Only France belongs on it. Five queries in Dgraph’s existing query language,
**DQL**, show how to answer different questions about the same money.

## Nine countries, three kinds of membership

This sample uses real data checked on 27 December 2026. Read across a row to see which groups a
country belongs to and which currency it uses at home. All answers below refer to these nine
countries.

| Country     | European Union | Schengen | Euro area | Domestic currency                |
| ----------- | -------------- | -------- | --------- | -------------------------------- |
| Andorra     | No             | No       | No        | EUR · euro by monetary agreement |
| Denmark     | Yes            | Yes      | No        | DKK · Danish krone               |
| France      | Yes            | Yes      | Yes       | EUR · euro                       |
| Germany     | Yes            | Yes      | Yes       | EUR · euro                       |
| Ireland     | Yes            | No       | Yes       | EUR · euro                       |
| Montenegro  | No             | No       | No        | EUR · euro in de facto use       |
| Norway      | No             | Yes      | No        | NOK · Norwegian krone            |
| Poland      | Yes            | Yes      | No        | PLN · Polish złoty               |
| Switzerland | No             | Yes      | No        | CHF · Swiss franc                |

Each country has a `member` edge for every “Yes” and one `currency` edge. Follow the five solid
arrows into **the same EUR node** to find the countries that use the euro at home. The dashed
`someShops` arrow shows that some Swiss shops accept euros. A detail stored on an edge is called a
**facet**. Here the `change` facet tells you that you get francs back.

```mermaid
flowchart LR
    accTitle: Domestic currencies and the Swiss shop example
    accDescr: Five countries use EUR at home. Switzerland uses CHF at home and has a separate link to EUR for shops that accept it.
    France -->|currency| EUR
    Germany -->|currency| EUR
    Ireland -->|currency| EUR
    Andorra -->|"currency (basis: Monetary agreement)"| EUR
    Montenegro -->|"currency (basis: De facto use)"| EUR
    Switzerland -.->|"someShops (change: CHF)"| EUR
    Switzerland -->|currency| CHF
```

Membership and domestic currency are complete for this sample, so we can subtract one group from
another. We only checked shop acceptance in Switzerland. An absent `someShops` edge leaves the
answer unknown. Even in Switzerland, each shop decides whether to take euros.

## Run the example

Run these five DQL queries on the sample data. For the separate GQL results, see
[the travel questions](../../03-examples.md#which-currency-should-i-bring).

Use a fresh, disposable Dgraph instance inside an
[isolated environment](../../README.md#run-the-dql-examples). The commands assume one Alpha and one
Zero, reachable only inside that environment, with no ACLs or published ports. From the checkout
root inside that environment, apply the
[schema](../../../../dgraph/cmd/alpha/gql/europe/testdata/schema.dql).

```sh
alpha=http://127.0.0.1:8080
curl -q --noproxy '*' -fsS --max-time 30 "$alpha/alter" --data-binary @dgraph/cmd/alpha/gql/europe/testdata/schema.dql
```

Check for `"code":"Success"` before loading the
[data](../../../../dgraph/cmd/alpha/gql/europe/testdata/countries.rdf) **once**. Repeating the
mutation creates another set of nodes. If a write times out, start again with a fresh instance.

```sh
curl -q --noproxy '*' -fsS --max-time 30 "$alpha/mutate?commitNow=true" \
  -H 'Content-Type: application/rdf' --data-binary @dgraph/cmd/alpha/gql/europe/testdata/countries.rdf
```

After the mutation reports success, save any one DQL block below as `query.dql` and run this
command. Check the JSON for `errors` even if the HTTP request succeeded. Discard the instance when
finished.

```sh
curl -q --noproxy '*' -fsS --max-time 15 "$alpha/query" \
  -H 'Content-Type: application/dql' --data-binary @query.dql
```

## 1. Does EU membership tell you what cash to bring?

Start at the EU node. Following `~member` walks the membership arrows backwards to the countries.
The `var` blocks name sets of node identifiers for later use. The two result blocks each start with
the same EU countries and keep different subsets.

```dql
{
  var(func: eq(area, "EU")) { eu as ~member }
  var(func: eq(area, "Schengen")) { schengen as ~member }
  var(func: eq(code, "EUR")) { usesEuro as ~currency }

  otherCurrency(func: uid(eu), orderasc: country)
    @filter(uid(schengen) AND NOT uid(usesEuro)) {
    country
    currency { code }
  }
  outsideSchengen(func: uid(eu), orderasc: country)
    @filter(uid(usesEuro) AND NOT uid(schengen)) {
    country
  }
}
```

**Denmark (DKK) and Poland (PLN)** belong to both the EU and Schengen and use another currency.
**Ireland** uses the euro and belongs to the EU while remaining outside Schengen.

## 2. Where outside the EU might a shop take euros?

Find the Schengen countries outside the EU. Read the domestic currency and any reported shop
practice side by side.

```dql
{
  var(func: eq(area, "EU")) { eu as ~member }
  var(func: eq(area, "Schengen")) { schengen as ~member }

  outsideEU(func: uid(schengen), orderasc: country) @filter(NOT uid(eu)) {
    country
    currency { code }
    someShops @facets(change) { code }
  }
}
```

The response below shows why Switzerland has two arrows. The shop takes EUR and gives change in CHF.
Switzerland has one national currency, the Swiss franc. For Norway this query tells us only the
domestic currency.

```json
{
  "outsideEU": [
    { "country": "Norway", "currency": { "code": "NOK" } },
    {
      "country": "Switzerland",
      "currency": { "code": "CHF" },
      "someShops": [{ "code": "EUR", "someShops|change": "CHF" }]
    }
  ]
}
```

## 3. Who uses the euro outside the euro area?

Walk backwards from EUR along `currency` alone. Remove euro area members and ask for the reason
attached to each remaining edge.

```dql
{
  var(func: eq(area, "Euro area")) { zone as ~member }
  var(func: eq(code, "EUR")) { usesEuro as ~currency }

  outsideZone(func: uid(usesEuro), orderasc: country) @filter(NOT uid(zone)) {
    country
    currency @facets(basis) { code }
  }
}
```

**Andorra** uses the euro under a monetary agreement with the EU. **Montenegro** uses it in practice
without such an agreement. The facet `currency|basis` distinguishes them. Switzerland drops out
because its only link to EUR is `someShops`.

## 4. Who shares Switzerland’s Schengen membership and Andorra’s currency?

Imagine the map only gives you two country names. Follow Switzerland to Schengen and back to all its
members. Follow Andorra to its currency and back to every country using it domestically. Keep the
countries reached by both paths.

```dql
{
  var(func: eq(country, "Switzerland")) {
    member @filter(eq(area, "Schengen")) { partners as ~member }
  }
  var(func: eq(country, "Andorra")) {
    currency { sameMoney as ~currency }
  }

  matches(func: uid(partners), orderasc: country) @filter(uid(sameMoney)) {
    country
  }
}
```

**France and Germany** each have a `member` arrow to Schengen and a `currency` arrow to EUR. Ireland
shares Andorra’s currency but misses the Schengen test. Poland passes the Schengen test but uses the
złoty. The Swiss `someShops` arrow drops out because this question only follows domestic currencies.

```mermaid
flowchart LR
    accTitle: Two countries satisfy both clues
    accDescr: France and Germany share Switzerland's Schengen membership and Andorra's currency. Poland and Ireland each satisfy only one clue.
    Switzerland -->|member| Schengen
    Poland -->|member| Schengen
    France -->|member| Schengen
    France -->|currency| EUR
    Germany -->|member| Schengen
    Germany -->|currency| EUR
    Ireland -->|currency| EUR
    Andorra -->|currency| EUR
```

## 5. How many countries point to the same euro?

The [ferry example](../../01-tickets.md#try-it-on-paper) counts two bookings for one sailing. Here
we count links into one currency node. Each filter restricts which countries contribute to that
count.

```dql
{
  var(func: eq(area, "Euro area")) { zone as ~member }
  var(func: eq(area, "Schengen")) { schengen as ~member }

  euro(func: eq(code, "EUR")) {
    domestic: count(~currency)
    inEuroArea: count(~currency) @filter(uid(zone))
    inBoth: count(~currency) @filter(uid(zone) AND uid(schengen))
    inShops: count(~someShops)
  }
}
```

```json
{ "euro": [{ "domestic": 5, "inEuroArea": 3, "inBoth": 2, "inShops": 1 }] }
```

Of the five domestic users, three belong to the euro area and two of those also belong to Schengen.
The last count measures countries with a recorded shop example. It tells us nothing about the number
of shops.

## Sources and verification

- The EU lists
  [EU countries by euro use](https://european-union.europa.eu/institutions-law-budget/euro/countries-using-euro_en).
  The Council lists
  [Schengen participants and exceptions](https://www.consilium.europa.eu/en/policies/schengen-area/).
- The European Commission explains
  [euro use outside the euro area](https://economy-finance.ec.europa.eu/euro/use-euro/euro-outside-euro-area_en).
  The European Central Bank lists
  [currency codes](https://www.ecb.europa.eu/stats/policy_and_exchange_rates/euro_reference_exchange_rates/html/index.en.html).
- Switzerland Tourism describes the
  [national currency](https://www.myswitzerland.com/en-ie/planning/about-switzerland/general-facts/money-and-shopping/currency/)
  and
  [paying in euros and receiving change](https://help.myswitzerland.com/hc/en-us/articles/213638185-Can-I-use-euros-to-pay-in-Switzerland).

All five DQL queries ran against the [regular Dgraph build](../../README.md#run-the-dql-examples) in
rootless Podman. We checked the country sets, currency codes, facets and counts against the table
and source notes. JSON examples show just the `data` object.
