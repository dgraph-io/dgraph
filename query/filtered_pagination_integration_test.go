//go:build integration2

/*
 * SPDX-FileCopyrightText: © 2017-2026 Istari Digital, Inc.
 * SPDX-License-Identifier: Apache-2.0
 */

package query

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dgraph-io/dgo/v250/protos/api"
	"github.com/dgraph-io/dgraph/v25/dgraphtest"
)

func TestFilteredFirstReverseEdge(t *testing.T) {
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
		<0x9000> <page.parents> <0xa000> .
		<0x9000> <page.parents> <0xa001> .
		<0x9000> <page.parents> <0xa002> .
		<0xb000> <page.score> "1" .
		<0xb001> <page.score> "2" .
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
		{"uid":"0xa001","items":[{"uid":"0xb001","label":"shared"},{"uid":"0xb100","label":"late"}]},
		{"uid":"0xa002"}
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
		})
	}
}
