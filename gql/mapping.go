//go:build gql_experiment

/*
 * SPDX-License-Identifier: Apache-2.0
 */

// Package gql defines the two fixed patterns and their read limits for the
// isolated GQL experiment. Only the test binary contains an HTTP handler.
package gql

// TypePredicate is the label field required by both mappings.
const TypePredicate = "dgraph.type"

// Mapping fixes the two node types and the stored link for one test deployment.
// Selection accepts only a complete, reviewed mapping. A caller cannot
// substitute DQL, even by supplying a mix of otherwise valid names.
type Mapping struct {
	Source, Relationship, Target, Predicate string
}

// BookingMapping follows one link from passenger to sailing.
func BookingMapping() Mapping {
	return Mapping{"Passenger", "BOOKED", "Sailing", "booked"}
}

// StreetMapping follows one link from delivery address to street.
func StreetMapping() Mapping {
	return Mapping{"Address", "ON_STREET", "Street", "on_street"}
}

// Selection keeps the internal response keys identical for both reads.
func (m Mapping) Selection() string {
	switch m {
	case BookingMapping():
		return `passengers(func: type(Passenger)) { uid booked @filter(type(Sailing)) { uid } }`
	case StreetMapping():
		return `passengers(func: type(Address)) { uid booked: on_street @filter(type(Street)) { uid } }`
	default:
		return ""
	}
}

// IsLink reports whether the predicate belongs to a supported pattern.
func IsLink(predicate string) bool {
	return predicate == BookingMapping().Predicate || predicate == StreetMapping().Predicate
}
