/*
 * SPDX-FileCopyrightText: © 2017-2026 Istari Digital, Inc.
 * SPDX-License-Identifier: Apache-2.0
 */

package x

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dgraph-io/badger/v4"
	bpb "github.com/dgraph-io/badger/v4/pb"
	"github.com/dgraph-io/ristretto/v2/z"
)

func TestStrictStream(t *testing.T) {
	db, err := badger.Open(badger.DefaultOptions("").WithInMemory(true).WithLogger(nil))
	require.NoError(t, err)
	defer func() { require.NoError(t, db.Close()) }()
	w := db.NewWriteBatch()
	defer w.Cancel()
	for i := range 7 {
		require.NoError(t, w.Set([]byte{byte('a' + i)}, []byte{byte(i)}))
	}
	require.NoError(t, w.Flush())
	boom := errors.New("test: conversion failed")
	for _, threaded := range []bool{false, true} {
		t.Run(fmt.Sprintf("threaded=%t", threaded), func(t *testing.T) {
			st := db.NewStream()
			st.NumGo = 1
			st.ChooseKey = func(it *badger.Item) bool { return string(it.Key()) != "b" }
			var calls []string
			convert := func(k []byte, it *badger.Iterator) (*bpb.KVList, error) {
				calls = append(calls, string(k))
				if string(k) == "c" {
					return &bpb.KVList{Kv: []*bpb.KV{{Key: k}}}, boom
				}
				return nil, nil
			}
			if threaded {
				st.UseKeyToListWithThreadId = true
				st.KeyToListWithThreadId = func(k []byte, it *badger.Iterator, _ int) (*bpb.KVList, error) {
					return convert(k, it)
				}
				st.FinishThread = func(int) (*bpb.KVList, error) { return &bpb.KVList{}, nil }
			} else {
				st.KeyToList = convert
			}
			st.Send = func(*z.Buffer) error {
				t.Error("unexpected partial output")
				return nil
			}
			require.ErrorIs(t, OrchestrateStrict(t.Context(), st), boom)
			require.Equal(t, []string{"a", "c"}, calls)
		})
	}
	t.Run("default_and_filter", func(t *testing.T) {
		st := db.NewStream()
		st.ChooseKey = func(it *badger.Item) bool { return string(it.Key()) == "f" }
		var keys []string
		st.Send = func(b *z.Buffer) error {
			l, err := badger.BufferToKVList(b)
			if err != nil {
				return err
			}
			for _, kv := range l.Kv {
				keys = append(keys, string(kv.Key))
			}
			return nil
		}
		require.NoError(t, OrchestrateStrict(t.Context(), st))
		require.Equal(t, []string{"f"}, keys)
	})
	t.Run("send_error", func(t *testing.T) {
		st := db.NewStream()
		st.Send = func(*z.Buffer) error { return boom }
		require.ErrorIs(t, OrchestrateStrict(t.Context(), st), boom)
	})
	t.Run("cancel_while_sending", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		st := db.NewStream()
		var exited atomic.Bool
		st.Send = func(*z.Buffer) error {
			cancel()
			exited.Store(true)
			return nil
		}
		require.ErrorIs(t, OrchestrateStrict(ctx, st), context.Canceled)
		require.True(t, exited.Load())
	})
	t.Run("cancel_before_read", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		require.ErrorIs(t, OrchestrateStrict(ctx, db.NewStream()), context.Canceled)
	})
}
