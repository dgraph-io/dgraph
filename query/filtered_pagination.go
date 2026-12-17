/*
 * SPDX-FileCopyrightText: © 2017-2026 Istari Digital, Inc.
 * SPDX-License-Identifier: Apache-2.0
 */

package query

import (
	"context"
	"errors"
	"fmt"
	"math"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/dgraph-io/dgraph/v25/algo"
	"github.com/dgraph-io/dgraph/v25/protos/pb"
)

// Bound the first read even on high-degree edges. Larger limits use the ordinary plan.
const filterPageSize = 128

// These checks establish the query shape. The worker serving the filter must
// also confirm that its plan is independent of the number of candidates.
func (sg *SubGraph) canPageFilteredEdges() bool {
	return sg.isUIDTraversal() &&
		sg.hasSmallForwardLimit() &&
		sg.supportsEarlyTermination() &&
		sg.hasSimpleEqualityFilter()
}

func (sg *SubGraph) isUIDTraversal() bool {
	return sg.SrcFunc == nil && len(sg.Children) > 0 && len(sg.SrcUIDs.GetUids()) > 0
}

func (sg *SubGraph) hasSmallForwardLimit() bool {
	p := &sg.Params
	return p.Count > 0 && p.Count <= filterPageSize && p.Offset == 0 && !p.DoCount
}

func (sg *SubGraph) supportsEarlyTermination() bool {
	p := &sg.Params
	// With explicit ordering, later candidates can displace earlier matches.
	if len(p.Order) > 0 || len(p.FacetsOrder) > 0 {
		return false
	}
	// The paged path only tracks UIDs and cannot keep facets aligned.
	if p.Facet != nil || sg.facetsFilter != nil {
		return false
	}
	// Cascade can remove matches after child evaluation.
	if p.Cascade != nil && len(p.Cascade.Fields) > 0 {
		return false
	}
	if p.IsGroupBy || p.Recurse || p.Shortest || p.IgnoreReflex || p.Expand != "" {
		return false
	}
	return len(p.Langs) == 0 && len(p.NeedsVar) == 0
}

func (sg *SubGraph) hasSimpleEqualityFilter() bool {
	if sg.FilterOp != "" || len(sg.Filters) != 1 {
		return false
	}
	f := sg.Filters[0]
	fn := f.SrcFunc
	if fn == nil || fn.Name != "eq" || len(fn.Args) == 0 {
		return false
	}
	if fn.IsCount || fn.IsLenVar || fn.IsValueVar {
		return false
	}
	if f.Attr == "" || f.Attr == "dgraph.type" || len(f.Filters) > 0 ||
		len(f.Params.NeedsVar) > 0 || len(f.Params.Langs) > 0 {
		return false
	}
	for _, arg := range fn.Args {
		if arg.IsValueVar {
			return false
		}
	}
	return true
}

func hasFullPage(rows []*pb.List) bool {
	for _, row := range rows {
		if len(row.Uids) == filterPageSize {
			return true
		}
	}
	return false
}

type pageTask func(context.Context, *pb.Query) (*pb.Result, error)

var errPagePlanUnconfirmed = errors.New("worker did not confirm the page plan")

// Keep speculative results out of the query graph. An older worker ignores
// unknown request fields, so each extension requires a positive acknowledgement.
// If any page cannot be used, run the original plan at the same read timestamp.
func (sg *SubGraph) processFilteredEdge(ctx context.Context, task *pb.Query, run pageTask) (
	*pb.Result, bool, error) {
	task.First = filterPageSize
	result, err := run(ctx, task)
	// The regular filter already sees the complete candidate set on short rows.
	if err != nil || !hasFullPage(result.UidMatrix) {
		return result, false, err
	}
	result.UidMatrix, err = sg.pageFilteredEdges(ctx, result.UidMatrix, run)
	if err == nil {
		return result, true, nil
	}
	if ctx.Err() != nil {
		return nil, false, ctx.Err()
	}
	code := status.Code(err)
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) ||
		code == codes.Canceled || code == codes.DeadlineExceeded {
		return nil, false, err
	}
	// The first task might still be in use by a hedged RPC. Build a fresh one.
	full, err := createTaskQuery(ctx, sg)
	if err != nil {
		return nil, false, err
	}
	sg.extraUIDs += uint64(len(sg.SrcUIDs.Uids))
	result, err = run(ctx, full)
	return result, false, err
}

// Each round sends one edge task for unfinished parents and one filter task for
// the union of their candidates. Neither task fans out per parent.
func (sg *SubGraph) pageFilteredEdges(ctx context.Context, rows []*pb.List, run pageTask) (
	[]*pb.List, error) {
	f := sg.Filters[0]
	if len(rows) != len(sg.SrcUIDs.Uids) {
		return nil, fmt.Errorf("expected %d UID rows, got %d", len(sg.SrcUIDs.Uids), len(rows))
	}
	accepted := make([]*pb.List, len(rows))
	active := make([]int, len(rows))
	for i := range rows {
		active[i] = i
		accepted[i] = &pb.List{}
	}

	// Grow geometrically, then read the tail in one task. This caps round trips
	// even if the predicate is very selective or never matches.
	size := filterPageSize
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		candidates := algo.MergeSorted(rows)
		if len(candidates.Uids) == 0 {
			break
		}
		filter, err := createTaskQuery(ctx, f)
		if err != nil {
			return nil, err
		}
		filter.FilterPage = true
		filter.UidList = candidates
		f.extraUIDs += uint64(len(candidates.Uids))
		result, err := run(ctx, filter)
		if err != nil {
			return nil, err
		}
		if !result.PagePlanConfirmed {
			return nil, errPagePlanUnconfirmed
		}
		matches := algo.MergeSorted(result.UidMatrix)
		next := active[:0]
		var cursors []uint64
		for i, row := range rows {
			idx := active[i]
			full := len(row.Uids) == size && size != math.MaxInt32
			var last uint64
			if full {
				last = row.Uids[len(row.Uids)-1]
			}
			algo.IntersectWith(row, matches, row)
			dst := accepted[idx]
			n := min(len(row.Uids), sg.Params.Count-len(dst.Uids))
			dst.Uids = append(dst.Uids, row.Uids[:n]...)
			if full && len(dst.Uids) < sg.Params.Count {
				next = append(next, idx)
				cursors = append(cursors, last)
			}
		}
		active = next
		if len(active) == 0 {
			break
		}

		// After a miss, read the tail at once rather than pay for more rounds.
		if size < 16*filterPageSize && len(matches.Uids) > 0 {
			size *= 4
		} else {
			size = math.MaxInt32
		}
		rows, err = sg.readEdgePage(ctx, run, active, cursors, size)
		if err != nil {
			return nil, err
		}
	}
	return accepted, nil
}

func (sg *SubGraph) readEdgePage(ctx context.Context, run pageTask, active []int,
	cursors []uint64, size int) ([]*pb.List, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	task, err := createTaskQuery(ctx, sg)
	if err != nil {
		return nil, err
	}
	task.Order = nil
	task.AfterUid = cursors[0]
	task.First = int32(size)
	task.UidList = &pb.List{Uids: make([]uint64, len(active))}
	for i, idx := range active {
		task.UidList.Uids[i] = sg.SrcUIDs.Uids[idx]
		// A common cursor (including a single parent) needs no wire extension.
		if cursors[i] != cursors[0] {
			task.AfterUid = 0
			task.AfterUids = cursors
		}
	}
	sg.extraUIDs += uint64(len(active))
	page, err := run(ctx, task)
	if err != nil {
		return nil, err
	}
	if len(task.AfterUids) != 0 && !page.PagePlanConfirmed {
		return nil, errPagePlanUnconfirmed
	}
	if len(page.UidMatrix) != len(active) {
		return nil, fmt.Errorf("expected %d UID rows, got %d", len(active), len(page.UidMatrix))
	}
	return page.UidMatrix, nil
}
