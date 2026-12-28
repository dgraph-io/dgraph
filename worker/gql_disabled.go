//go:build !gql_experiment

/*
 * SPDX-License-Identifier: Apache-2.0
 */

package worker

import (
	"context"

	"github.com/dgraph-io/dgraph/v25/protos/pb"
)

// Ordinary reads retain the existing tablet discovery path.
func taskGroup(_ context.Context, q *pb.Query) (gid uint32, localOnly bool, err error) {
	gid, err = groups().BelongsToReadOnly(q.Attr, q.ReadTs)
	return gid, false, err
}
