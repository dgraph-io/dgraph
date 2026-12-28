//go:build !gql_experiment

/*
 * SPDX-License-Identifier: Apache-2.0
 */

package edgraph

import "context"

// Ordinary builds always use the existing DQL policy and diagnostics.
func isGQLRead(context.Context) bool                 { return false }
func authorizeGQLRead(context.Context) (bool, error) { return false, nil }
