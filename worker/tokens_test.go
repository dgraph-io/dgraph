//go:build integration

/*
 * SPDX-FileCopyrightText: © 2017-2026 Istari Digital, Inc.
 * SPDX-License-Identifier: Apache-2.0
 */

package worker

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dgraph-io/badger/v4"
	"github.com/dgraph-io/dgraph/v25/schema"
	"github.com/dgraph-io/dgraph/v25/tok"
	"github.com/dgraph-io/dgraph/v25/types"
	"github.com/dgraph-io/dgraph/v25/x"
)

// TestGetInequalityTokensMaxTokens checks that maxTokens bounds how many index keys an inequality
// function lists, and that it never changes the tokens when they fit.
func TestGetInequalityTokensMaxTokens(t *testing.T) {
	const hours = 100
	attr := x.AttrInRootNamespace("ineq_tokens_at")
	require.NoError(t, schema.ParseBytes([]byte(`ineq_tokens_at: datetime @index(hour) .`), 1))

	// One index key per hour, written straight to the store as a committed index would be.
	start := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	hourToken := func(i int) string {
		tokens, err := tok.BuildTokens(start.Add(time.Duration(i)*time.Hour), tok.HourTokenizer{})
		require.NoError(t, err)
		return tokens[0]
	}
	txn := pstore.NewTransactionAt(timestamp(), true)
	for i := 0; i < hours; i++ {
		require.NoError(t, txn.SetEntry(badger.NewEntry(x.IndexKey(attr, hourToken(i)), nil)))
	}
	require.NoError(t, txn.CommitAt(timestamp(), nil))
	readTs := timestamp()

	val := func(i int) types.Val {
		return types.Val{Tid: types.DateTimeID, Value: start.Add(time.Duration(i) * time.Hour)}
	}
	tokens := func(f string, maxTokens int, vals ...types.Val) []string {
		out, _, err := getInequalityTokens(context.Background(), readTs, attr, f, "", vals, maxTokens)
		require.NoError(t, err)
		return out
	}

	cases := []struct {
		name string
		f    string
		vals []types.Val
	}{
		{"ge", "ge", []types.Val{val(10)}},
		{"gt", "gt", []types.Val{val(10)}},
		{"le", "le", []types.Val{val(90)}},
		{"lt", "lt", []types.Val{val(90)}},
		{"between", "between", []types.Val{val(20), val(70)}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			all := tokens(c.f, -1, c.vals...)
			require.NotEmpty(t, all)

			// A bound the full list fits in changes nothing.
			require.Equal(t, all, tokens(c.f, len(all), c.vals...))
			require.Equal(t, all, tokens(c.f, len(all)+50, c.vals...))

			// A smaller bound stops early, one token past it, and keeps the leading tokens.
			for _, max := range []int{0, 1, len(all) / 2, len(all) - 1} {
				got := tokens(c.f, max, c.vals...)
				require.Len(t, got, max+1, "maxTokens=%d", max)
				require.Equal(t, all[:max+1], got, "maxTokens=%d", max)
			}
		})
	}
}
