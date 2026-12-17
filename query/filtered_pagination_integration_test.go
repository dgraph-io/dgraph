//go:build integration2

/*
 * SPDX-FileCopyrightText: © 2017-2026 Istari Digital, Inc.
 * SPDX-License-Identifier: Apache-2.0
 */

package query

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dgraph-io/dgo/v250/protos/api"
	"github.com/dgraph-io/dgraph/v25/dgraphapi"
	"github.com/dgraph-io/dgraph/v25/dgraphtest"
)

func TestFilteredFirstReverseEdge(t *testing.T) {
	// One parent finishes immediately, one has no match, and two need
	// another batch with different cursors (0xb080 and 0xb081).
	var data strings.Builder
	for i := 0; i < 1000; i++ {
		fmt.Fprintf(&data, "<%#x> <page.link> <0xa000> .\n", 0xb000+i)
		if i > 0 {
			fmt.Fprintf(&data, "<%#x> <page.link> <0xa001> .\n", 0xb000+i)
		}
		if i > 1 {
			fmt.Fprintf(&data, "<%#x> <page.link> <0xa003> .\n", 0xb000+i)
		}
	}
	data.WriteString(`
		<0x9000> <page.parents> <0xa000> .
		<0x9000> <page.parents> <0xa001> .
		<0x9000> <page.parents> <0xa002> .
		<0x9000> <page.parents> <0xa003> .
		<0xb000> <page.score> "1" .
		<0xb001> <page.score> "2" .
		<0xb081> <page.score> "2" .
		<0xb100> <page.score> "1" .
		<0xb101> <page.score> "2" .
		<0xb000> <page.label> "first" .
		<0xb001> <page.label> "shared" .
		<0xb100> <page.label> "late" .
		<0xb002> <page.link> <0xa002> .
	`)
	const schema = `
		page.parents: [uid] .
		page.link: [uid] @reverse .
		page.score: int .
		page.label: string .
	`
	const q = `{
		q(func: uid(0x9000)) {
			parents: page.parents {
				uid
				items: ~page.link(first: 2) @filter(eq(page.score, [1, 2])) {
					uid
					label: page.label
				}
			}
		}
	}`
	const want = `{"q":[{"parents":[
		{"uid":"0xa000","items":[{"uid":"0xb000","label":"first"},{"uid":"0xb001","label":"shared"}]},
		{"uid":"0xa001","items":[{"uid":"0xb001","label":"shared"},{"uid":"0xb081"}]},
		{"uid":"0xa002"},
		{"uid":"0xa003","items":[{"uid":"0xb081"},{"uid":"0xb100","label":"late"}]}
	]}]}`

	for _, tc := range []struct {
		name    string
		flag    string
		enabled bool
	}{
		{"default", "", false},
		{"disabled", "enable-filtered-edge-pagination=false", false},
		{"enabled", "enable-filtered-edge-pagination=true", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conf := dgraphtest.NewClusterConfig()
			if tc.flag != "" {
				conf = conf.WithStartupArg("feature-flags", tc.flag)
			}
			c, err := dgraphtest.NewLocalCluster(conf)
			require.NoError(t, err)
			defer func() { c.Cleanup(t.Failed()) }()
			require.NoError(t, c.Start())
			gc, cleanup, err := c.Client()
			require.NoError(t, err)
			defer cleanup()

			_, _, err = gc.AllocateUIDs(context.Background(), 65536)
			require.NoError(t, err)
			require.NoError(t, gc.SetupSchema(schema))
			_, err = gc.Mutate(&api.Mutation{SetNquads: []byte(data.String()), CommitNow: true})
			require.NoError(t, err)
			res, err := gc.Query(q)
			require.NoError(t, err)
			require.JSONEq(t, want, string(res.Json))
			processed := res.Metrics.NumUids["page.score"]
			if tc.enabled {
				require.Positive(t, processed)
				require.Less(t, processed, uint64(1000))
			} else {
				require.Equal(t, uint64(1000), processed)
			}
			checkFilteredFirstEquality(t, gc)
		})
	}
}

// Compare both traversals at the same read timestamp. A two-UID tail can make
// an indexed eq switch from token lookup to direct comparison. The unbounded
// traversal is the reference even when the tokenizer changes how eq matches.
func checkFilteredFirstEquality(t *testing.T, gc *dgraphapi.GrpcClient) {
	t.Helper()
	require.NoError(t, gc.SetupSchema(`
		page.edge: [uid] .
		page.plain: string .
		page.exact: string @index(exact) .
		page.trigram: string @index(trigram) .
		page.hash: string @index(sha256) .
	`))
	var data strings.Builder
	for uid := 0x101; uid <= 0x182; uid++ {
		fmt.Fprintf(&data, "<0x1> <page.edge> <%#x> .\n", uid)
	}
	for _, attr := range []string{"page.plain", "page.exact", "page.trigram"} {
		fmt.Fprintf(&data, "<0x101> <%s> \"xy\" .\n", attr)
		fmt.Fprintf(&data, "<0x181> <%s> \"xy\" .\n", attr)
		fmt.Fprintf(&data, "<0x182> <%s> \"abc\" .\n", attr)
	}
	hash := strings.Repeat("a", 64)
	fmt.Fprintf(&data, "<0x181> <page.hash> \"%stail\" .\n", hash)
	_, err := gc.Mutate(&api.Mutation{SetNquads: []byte(data.String()), CommitNow: true})
	require.NoError(t, err)

	for _, tc := range []struct {
		attr, args string
		first      int
	}{
		{"page.plain", `["abc", "xy"]`, 1},
		{"page.exact", `["abc", "xy"]`, 1},
		{"page.trigram", `["abc", "xy"]`, 1},
		{"page.trigram", `["abc", "xy"]`, 3},
		{"page.hash", fmt.Sprintf("%q", hash), 1},
	} {
		t.Run(fmt.Sprintf("%s/first=%d", tc.attr, tc.first), func(t *testing.T) {
			res, err := gc.Query(fmt.Sprintf(`{
				q(func: uid(0x1)) {
					uid
					all: page.edge @filter(eq(%[1]s, %[2]s)) { uid }
					limited: page.edge(first: %[3]d) @filter(eq(%[1]s, %[2]s)) { uid }
				}
			}`, tc.attr, tc.args, tc.first))
			require.NoError(t, err)
			var result struct {
				Q []struct{ All, Limited []struct{ UID string } }
			}
			require.NoError(t, json.Unmarshal(res.Json, &result))
			require.Len(t, result.Q, 1)
			row := result.Q[0]
			require.Equal(t, row.All[:min(tc.first, len(row.All))], row.Limited)
		})
	}
}
