/*
 * SPDX-FileCopyrightText: © 2026 Istari Digital, Inc.
 * SPDX-License-Identifier: Apache-2.0
 */

package worker

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

func TestQueryHedgeDelay(t *testing.T) {
	for _, tc := range []struct {
		name         string
		delay        time.Duration
		firstLatency time.Duration
		firstErr     error
		wantReplica  string
		wantElapsed  time.Duration
	}{
		{"fast primary", time.Second, time.Millisecond, nil, "first", time.Millisecond},
		{"slow primary", 3 * time.Second, 5 * time.Second, nil, "second", 3 * time.Second},
		{"disabled", 0, 5 * time.Second, nil, "first", 5 * time.Second},
		{"early error", time.Second, time.Millisecond, errors.New("unavailable"), "second", time.Millisecond},
		{"error with hedging disabled", 0, time.Millisecond, errors.New("unavailable"), "second", time.Millisecond},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				reply, err := requestWithBackup(t.Context(), []string{"first", "second"}, tc.delay,
					func(ctx context.Context, replica string) (interface{}, error) {
						if replica == "second" {
							return replica, nil
						}
						select {
						case <-time.After(tc.firstLatency):
							return replica, tc.firstErr
						case <-ctx.Done():
							return nil, ctx.Err()
						}
					})
				require.NoError(t, err)
				require.Equal(t, tc.wantReplica, reply)
				require.Equal(t, tc.wantElapsed, time.Since(start))
			})
		})
	}
}
