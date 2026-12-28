// SPDX-License-Identifier: Apache-2.0

package main

// Each entry describes a user-visible contract. Only reviewed text, never
// raw test output, goes to GitHub or Trunk.
type scenario struct {
	purpose, expected, risk string
}

type suite struct {
	pkg   string // Empty for live tests, which share the Alpha test harness.
	cases map[string]scenario
}

var suites = map[string]suite{
	"unit-task": {"./gql", map[string]scenario{
		"TestReadScope": {
			"Keep a clerk on the verified timetable.",
			"Only the selected tenant, fields and timestamp pass.",
			"Another company's bookings could appear on the list.",
		},
		"TestReadCancellation": {
			"Stop a canceled print request before dispatch.",
			"No tablet lookup or partial result follows cancellation.",
			"The clerk could print an incomplete list.",
		},
	}},
	"unit-worker": {"./worker", map[string]scenario{
		"TestFerryTabletLoss": {
			"Distinguish unavailable bookings from an empty sailing.",
			"Both local lookups stop when the assignment disappears.",
			"Passengers could be told their bookings are gone.",
		},
		"TestFerryLocalAssignment": {
			"Keep the booking lookup local and consistent.",
			"Reject the wrong tenant, field, direction or snapshot.",
			"The desk could read the wrong timetable.",
		},
		"TestFerryMappingBoundary": {
			"Keep a delivery planner on street data.",
			"Both worker checks allow only the mapped link and type.",
			"A planner could see ticket data.",
		},
		"TestFerryReadPolicy": {
			"Check both grants together before printing.",
			"Two partial grants at different times never authorize a read.",
			"A former clerk could still see bookings.",
		},
	}},
	"unit-guide": {"./dgraph/cmd/alpha/gql/internal/guide", map[string]scenario{
		"TestGuideInputs": {
			"Allow readable stop names while checking the question.",
			"Renaming works. Bad fields and excessive hop bounds fail.",
			"A typo could look like a route with no stops.",
		},
		"TestGuideBounds": {
			"Bound searches even when no destination matches.",
			"Cancellation and both work and row limits give no partial table.",
			"A rider could wait indefinitely or see an incomplete list.",
		},
		"TestGuideInventory": {
			"Check every road points to a known place.",
			"Reject missing records before planning the ride.",
			"A missing record could hide a usable route.",
		},
		"TestGuideBindings": {
			"Let the rider reuse a road variable for a destination.",
			"Both routes to Pier survive the change of scope.",
			"A real destination could disappear.",
		},
	}},
	"unit-city": {"./dgraph/cmd/alpha/gql/city", map[string]scenario{
		"TestOfficeRoads": {
			"Count arrivals to plan a commute.",
			"Office appears three times and Harbour once.",
			"A rider could follow a one-way street backwards.",
		},
		"TestBridgeDetour": {
			"Plan a legal ride with A closed on the small map.",
			"Only the six-minute ride over B remains. One hop is insufficient.",
			"The route could use a forbidden shortcut or revisit Home.",
		},
	}},
	"unit-europe": {"./dgraph/cmd/alpha/gql/europe", map[string]scenario{
		"TestGroupMemberships": {
			"Preserve each country's separate memberships.",
			"Six links remain, including three to Schengen.",
			"A traveler could miss a member country.",
		},
		"TestCurrencyCounts": {
			"Count countries even when a shop observation is absent.",
			"The small EUR graph gives 2, 1, 0, 1 and absent GBP gives four zeros.",
			"A traveler could mistake shop acceptance for domestic use.",
		},
	}},
	"unit-bookstore": {"./dgraph/cmd/alpha/gql/bookstore", map[string]scenario{
		"TestDirectCalls": {
			"Keep each direct call when a helper has several callers.",
			"Two calls reach applyCoupon and one reaches calculateDiscount.",
			"A maintainer could miss a dependency.",
		},
		"TestCallerCoverage": {
			"Give one warning for a shared untested caller.",
			"NOT EXISTS excludes the covered caller. DISTINCT keeps one warning per remaining caller.",
			"A maintainer could overlook a real testing gap.",
		},
	}},
	"unit-ferry": {"./dgraph/cmd/alpha/gql/ferry", map[string]scenario{
		"TestFerryMappings": {
			"Pair each question with its own inventory.",
			"Only a complete approved mapping selects a read.",
			"A street lookup could count tickets.",
		},
		"TestFerrySetupCancellation": {
			"Wait for the latest confirmed ticket.",
			"Canceled setup stops before inspecting the graph.",
			"A recent booking could be missing.",
		},
		"TestFerryColumn": {
			"Limit a ticket to the requested column.",
			"Reject extra identifiers and malformed rows.",
			"Private details could appear on a ticket.",
		},
		"TestFerryAttribution": {
			"Keep the audit trail useful to the right company.",
			"Check the tenant and both audit files without exposing private details.",
			"An operator could investigate the wrong company.",
		},
		"TestParseFerry": {
			"Let a clerk choose readable variable names.",
			"Renaming a sailing changes its column and preserves source positions.",
			"A valid ticket query could return the wrong column.",
		},
		"TestParseFerryDiagnostics": {
			"Help a clerk repair an invalid question.",
			"Report the category and position without starting a read.",
			"An unsupported request could execute.",
		},
		"FuzzParseFerry": {
			"Replay parser seeds that include awkward ticket questions.",
			"Accept only complete matches that return the bound sailing.",
			"Malformed input could crash the ticket desk.",
		},
		"TestFerryProjection": {
			"Check who owns each ticket, even when totals agree.",
			"Keep both shared tickets and reject swapped passengers.",
			"A passenger could board the wrong ferry.",
		},
		"TestFerryGuideStatements": {
			"Make every larger question reach the fixed parser.",
			"All fifteen inputs are distinct and fit one request.",
			"A duplicate or oversized query could mask missing coverage.",
		},
	}},
	"mutations-city": {"./systest/gql/city", map[string]scenario{
		"TestCityMutation": {
			"Reverse the road direction. Count arrivals to plan a commute.",
			"TestOfficeRoads passes first, then fails on the changed source.",
			"A rider could follow a one-way street backwards.",
		},
		"TestBridgeAccessMutation": {
			"Ignore the road filter. Plan a legal ride with A closed on the small map.",
			"TestBridgeDetour passes first, then fails on the changed source.",
			"The route could use a forbidden shortcut or revisit Home.",
		},
		"TestRepeatedStopsMutation": {
			"Allow repeated stops. Plan a legal ride with A closed on the small map.",
			"TestBridgeDetour passes first, then fails on the changed source.",
			"The route could use a forbidden shortcut or revisit Home.",
		},
	}},
	"mutations-europe": {"./systest/gql/europe", map[string]scenario{
		"TestEuropeMutation": {
			"Merge repeated memberships. Preserve each country's separate memberships.",
			"TestGroupMemberships passes first, then fails on the changed source.",
			"A traveler could miss a member country.",
		},
		"TestConditionalCountMutation": {
			"Ignore the counting condition. Count countries even when a shop observation is absent.",
			"TestCurrencyCounts passes first, then fails on the changed source.",
			"A traveler could mistake shop acceptance for domestic use.",
		},
		"TestOptionalMatchMutation": {
			"Drop rows without a match. Count countries even when a shop observation is absent.",
			"TestCurrencyCounts passes first, then fails on the changed source.",
			"A traveler could mistake shop acceptance for domestic use.",
		},
	}},
	"mutations-bookstore": {"./systest/gql/bookstore", map[string]scenario{
		"TestBookstoreMutation": {
			"Keep only the first callee. Keep each direct call when a helper has several callers.",
			"TestDirectCalls passes first, then fails on the changed source.",
			"A maintainer could miss a dependency.",
		},
		"TestDuplicateCallersMutation": {
			"Ignore DISTINCT. Give one warning for a shared untested caller.",
			"TestCallerCoverage passes first, then fails on the changed source.",
			"A maintainer could overlook a real testing gap.",
		},
		"TestRecordedCoverageMutation": {
			"Ignore the test inventory. Give one warning for a shared untested caller.",
			"TestCallerCoverage passes first, then fails on the changed source.",
			"A maintainer could overlook a real testing gap.",
		},
	}},
	"mutations-ferry": {"./systest/gql/ferry", map[string]scenario{
		"TestFerryMutations/ignore_the_final_fixture_commit": {
			"Ignore the last commit. Wait for the latest confirmed ticket.",
			"TestFerrySetupCancellation passes first, then fails on the changed source.",
			"A recent booking could be missing.",
		},
		"TestFerryMutations/count_bookings_in_the_street_inventory": {
			"Count bookings for streets. Pair each question with its own inventory.",
			"TestFerryMappings passes first, then fails on the changed source.",
			"A street lookup could count tickets.",
		},
		"TestFerryMutations/unbound_return": {
			"Return an unbound name. Help a clerk repair an invalid question.",
			"TestParseFerryDiagnostics passes first, then fails on the changed source.",
			"An unsupported request could execute.",
		},
		"TestFerryMutations/wrong_passenger": {
			"Stop checking who booked each sailing. Check who owns each ticket, even when totals agree.",
			"TestFerryProjection passes first, then fails on the changed source.",
			"A passenger could board the wrong ferry.",
		},
		"TestFerryMutations/assume_the_default_tenant": {
			"Accept a missing tenant. Keep the audit trail useful to the right company.",
			"TestFerryAttribution passes first, then fails on the changed source.",
			"An operator could investigate the wrong company.",
		},
		"TestFerryMutations/ignore_an_extra_identifier": {
			"Allow an extra identifier. Limit a ticket to the requested column.",
			"TestFerryColumn passes first, then fails on the changed source.",
			"Private details could appear on a ticket.",
		},
	}},
	"mutations-core": {"./systest/gql", map[string]scenario{
		"TestGQLMutations/allow_a_stale_snapshot": {
			"Accept a stale timestamp. Keep a clerk on the verified timetable.",
			"TestReadScope passes first, then fails on the changed source.",
			"Another company's bookings could appear on the list.",
		},
		"TestGQLMutations/accept_another_local_predicate": {
			"Accept a different local field. Keep a clerk on the verified timetable.",
			"TestReadScope passes first, then fails on the changed source.",
			"Another company's bookings could appear on the list.",
		},
		"TestGQLMutations/read_streets_on_a_booking_grant": {
			"Use ticket permissions for addresses. Check both grants together before printing.",
			"TestFerryReadPolicy passes first, then fails on the changed source.",
			"A former clerk could still see bookings.",
		},
		"TestGQLMutations/either_grant": {
			"Allow either grant alone. Check both grants together before printing.",
			"TestFerryReadPolicy passes first, then fails on the changed source.",
			"A former clerk could still see bookings.",
		},
		"TestGuideBudgetMutation": {
			"Remove the traversal budget. Bound searches even when no destination matches.",
			"TestGuideBounds passes first, then fails on the changed source.",
			"A rider could wait indefinitely or see an incomplete list.",
		},
	}},
	"ferry": {"", map[string]scenario{
		"TestFerryWalkthrough": {
			"Print every ticket and protect the ticket list.",
			"The empty desk then shows F1, F2, F2. A visitor gets 403.",
			"One passenger could lose their ticket or see someone else's.",
		},
	}},
	"street": {"", map[string]scenario{
		"TestFerryWalkthrough": {
			"Deliver to both addresses on Cedar Lane.",
			"Two street references survive. The depot and other mappings stay out.",
			"Returning each street once could skip a delivery.",
		},
	}},
	"resilience": {"", map[string]scenario{
		"TestFerryDemo/limits": {
			"Print at capacity while Zero is offline.",
			"All 1,000 verified tickets remain available. Exceeding any limit closes the route.",
			"An outage could turn a full sailing into an empty list.",
		},
		"TestFerryDemo/matrix": {
			"Preserve direction and repeated arrivals in either insertion order.",
			"Each graph gives the same authorized rows and refuses unauthorized readers.",
			"Reloading identical data could change who gets a ticket.",
		},
	}},
	"clients-baseline": {"", map[string]scenario{
		"TestFerryClients": {
			"Keep DQL and GraphQL working for harbor staff with no GQL route.",
			"Operators can update the beacon and visitors cannot.",
			"Existing clients could lose access or allow unauthorized changes.",
		},
	}},
	"clients-experiment": {"", map[string]scenario{
		"TestFerryClients": {
			"Keep DQL and GraphQL working for harbor staff with no GQL route.",
			"Operators can update the beacon and visitors cannot.",
			"Existing clients could lose access or allow unauthorized changes.",
		},
	}},
	"examples-city": {"", map[string]scenario{
		"TestGQLExamples/city/firstTurn": {
			"Choose the first turn from Home.",
			"Park takes one minute, Station two and School three.",
			"The rider could lose time on the first turn.",
		},
		"TestGQLExamples/city/crossingQuery": {
			"Check whether crossing C works for the return trip.",
			"Library and Hospital connect in both directions.",
			"The rider could be stranded on the way home.",
		},
		"TestGQLExamples/city/bikeRoutes": {
			"Compare legal rides without visiting a place twice.",
			"Four paths take 6, 8, 8 and 11 minutes.",
			"A tie could hide a different crossing.",
		},
		"TestGQLExamples/city/bridgeClosure": {
			"Reach work by 09:00 after leaving at 08:50 with B closed.",
			"Only A at eight minutes and C at eleven remain.",
			"Following a closed bridge or taking C could make the rider late.",
		},
	}},
	"examples-europe": {"", map[string]scenario{
		"TestGQLExamples/europe/cashQuery": {
			"Decide where to bring other cash within the EU and Schengen.",
			"Denmark uses DKK and Poland uses PLN in the sample.",
			"A traveler could bring only euros.",
		},
		"TestGQLExamples/europe/outsideQuery": {
			"Separate currency use from Schengen membership.",
			"Ireland is the only matching country in the sample.",
			"A traveler could infer border rules from a currency.",
		},
		"TestGQLExamples/europe/shopQuery": {
			"Check shop payments without discarding missing observations.",
			"Norway keeps two missing values. The Swiss shop takes EUR and gives CHF.",
			"Missing evidence could look like a refusal.",
		},
		"TestGQLExamples/europe/basisQuery": {
			"Explain why countries outside the euro area use euros.",
			"Andorra has an agreement and Montenegro uses EUR in practice.",
			"A reader could confuse use with membership.",
		},
		"TestGQLExamples/europe/clueQuery": {
			"Combine Switzerland's Schengen membership with Andorra's currency.",
			"France and Germany satisfy both clues.",
			"A country matching just one clue could appear.",
		},
		"TestGQLExamples/europe/euroCounts": {
			"Separate domestic use, memberships and shop observations.",
			"Five domestic users, three in the euro area, two in both groups and one shop observation.",
			"Counting a shared currency once could hide four countries.",
		},
	}},
	"examples-bookstore": {"", map[string]scenario{
		"TestGQLExamples/bookstore/directCallers": {
			"Locate direct callers before retiring calculateDiscount.",
			"Both applyCoupon and monthlyRevenue call it.",
			"A pricing change could break reports.",
		},
		"TestGQLExamples/bookstore/discountPaths": {
			"Find every request that reaches the old discount function.",
			"Two paths start at POST /offers and one at GET /reports.",
			"Testing checkout alone could miss a broken endpoint.",
		},
		"TestGQLExamples/bookstore/cycleQuery": {
			"Check which helper calls relatedTitles back.",
			"The return call comes from relatedAuthors.",
			"A maintainer could miss a cycle.",
		},
		"TestGQLExamples/bookstore/untestedCallers": {
			"Focus new tests on callers with no recorded coverage.",
			"Only monthlyRevenue and renewalOffer appear, once each.",
			"A risky caller could go untested.",
		},
		"TestGQLExamples/bookstore/changeQuery": {
			"Trace the change touching both pricing functions.",
			"Only c08 in the fictional history changed both.",
			"The team could revert an unrelated change.",
		},
	}},
}
