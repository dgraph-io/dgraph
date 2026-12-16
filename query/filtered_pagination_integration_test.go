//go:build integration

/*
 * SPDX-FileCopyrightText: © 2017-2026 Istari Digital, Inc.
 * SPDX-License-Identifier: Apache-2.0
 */

package query

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestFilteredFirstReverseEdge(t *testing.T) {
	setSchema("page.link: [uid] @reverse .\npage.score: int .")
	t.Cleanup(func() {
		dropPredicate("page.link")
		dropPredicate("page.score")
	})
	// The first row is satisfied on page one. The second shares a match
	// with it but needs another page. The third has no matching edge.
	var data strings.Builder
	for i := 0; i < 1000; i++ {
		fmt.Fprintf(&data, "<%#x> <page.link> <0xa000> .\n", 0xb000+i)
		if i > 0 {
			fmt.Fprintf(&data, "<%#x> <page.link> <0xa001> .\n", 0xb000+i)
		}
	}
	data.WriteString(`
		<0xb000> <page.score> "1" .
		<0xb001> <page.score> "2" .
		<0xb100> <page.score> "1" .
		<0xb101> <page.score> "2" .
		<0xb002> <page.link> <0xa002> .
	`)
	require.NoError(t, addTriplesToCluster(data.String()))
	q := `{
		q(func: uid(0xa000, 0xa001, 0xa002)) {
			uid
			items: ~page.link(first: 2) @filter(eq(page.score, [1, 2])) { uid }
		}
	}`
	require.JSONEq(t, `{"data":{"q":[
		{"uid":"0xa000","items":[{"uid":"0xb000"},{"uid":"0xb001"}]},
		{"uid":"0xa001","items":[{"uid":"0xb001"},{"uid":"0xb100"}]},
		{"uid":"0xa002"}
	]}}`, processQueryNoErr(t, q))
	metrics := processQueryForMetrics(t, q)
	require.Positive(t, metrics.NumUids["page.score"])
	require.Less(t, metrics.NumUids["page.score"], uint64(1000))
}
