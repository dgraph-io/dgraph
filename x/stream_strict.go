/*
 * SPDX-FileCopyrightText: © 2017-2026 Istari Digital, Inc.
 * SPDX-License-Identifier: Apache-2.0
 */

package x

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/dgraph-io/badger/v4"
	bpb "github.com/dgraph-io/badger/v4/pb"
	"github.com/dgraph-io/ristretto/v2/z"
)

// OrchestrateStrict consumes a fresh stream whose selected keys are all required.
// Badger v4.9.6 logs conversion errors and continues. Preserve the first one,
// skip new conversions and sends, and let Badger drain its workers. Cancelling
// from a converter can let Orchestrate return while Send is still running.
func OrchestrateStrict(ctx context.Context, s *badger.Stream) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var first atomic.Pointer[error]
	choose := s.ChooseKey
	s.ChooseKey = func(item *badger.Item) bool {
		return first.Load() == nil && ctx.Err() == nil && (choose == nil || choose(item))
	}
	record := func(list *bpb.KVList, err error) (*bpb.KVList, error) {
		if err != nil {
			cause := fmt.Errorf("%s: %w", strings.TrimSuffix(s.LogPrefix, ":"), err)
			first.CompareAndSwap(nil, &cause)
			return nil, nil // No partial result. Report the original cause to the caller below.
		}
		return list, nil
	}
	if s.UseKeyToListWithThreadId {
		convert := s.KeyToListWithThreadId
		s.KeyToListWithThreadId = func(k []byte, it *badger.Iterator, id int) (*bpb.KVList, error) {
			return record(convert(k, it, id))
		}
	} else {
		convert := s.KeyToList
		if convert == nil {
			convert = s.ToList
		}
		s.KeyToList = func(k []byte, it *badger.Iterator) (*bpb.KVList, error) {
			return record(convert(k, it))
		}
	}

	// Protect the caller's writer on external cancellation too. Badger has a
	// single sender, so this lock is taken per batch, never per key.
	send := s.Send
	var mu sync.Mutex
	closed := false
	s.Send = func(buf *z.Buffer) error {
		mu.Lock()
		defer mu.Unlock()
		if closed || first.Load() != nil || ctx.Err() != nil {
			return nil
		}
		if err := send(buf); err != nil {
			first.CompareAndSwap(nil, &err)
			return err
		}
		return nil
	}
	err := s.Orchestrate(ctx)
	mu.Lock()
	closed = true
	mu.Unlock()
	if cause := first.Load(); cause != nil {
		return *cause
	}
	if err != nil {
		return err
	}
	return ctx.Err()
}
