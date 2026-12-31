/*
 * SPDX-FileCopyrightText: © 2017-2026 Istari Digital, Inc.
 * SPDX-License-Identifier: Apache-2.0
 */

package worker

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dgraph-io/dgraph/v25/posting"
	"github.com/dgraph-io/dgraph/v25/protos/pb"
)

func TestEmbeddedInitResetsOracle(t *testing.T) {
	oldNode, oldStore, oldTs := gr.Node, pstore, posting.Oracle().MaxAssigned()
	defer func() {
		gr.Node, pstore = oldNode, oldStore
		posting.Oracle().ProcessDelta(&pb.OracleDelta{MaxAssigned: oldTs})
	}()

	posting.Oracle().ProcessDelta(&pb.OracleDelta{MaxAssigned: oldTs + 100})
	InitForLite(nil)
	require.Zero(t, posting.Oracle().MaxAssigned())
}
