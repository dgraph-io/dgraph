//go:build gql_experiment

/*
 * SPDX-License-Identifier: Apache-2.0
 */

package bookstore

import "testing"

// TestDirectCalls tests which calls a developer must check before changing
// a coupon. Expect both callers of applyCoupon, but just one direct call
// to calculateDiscount, even though two paths reach it.
func TestDirectCalls(t *testing.T) {
	Calls().CheckProjection(t, `{"passengers":[
        {"uid":"previewOffer","booked":[{"uid":"renewalOffer"},{"uid":"priceWithCoupon"}]},
        {"uid":"priceWithCoupon","booked":[{"uid":"applyCoupon"}]},
        {"uid":"renewalOffer","booked":[{"uid":"applyCoupon"}]},
        {"uid":"applyCoupon","booked":[{"uid":"calculateDiscount"}]}
    ]}`)
}
