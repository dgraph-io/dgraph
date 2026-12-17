/*
 * SPDX-FileCopyrightText: © 2017-2026 Istari Digital, Inc.
 * SPDX-License-Identifier: Apache-2.0
 */

package query

import (
	"context"
	"fmt"
	"math"
	"strings"

	"github.com/dgraph-io/dgraph/v25/algo"
	"github.com/dgraph-io/dgraph/v25/protos/pb"
	"github.com/dgraph-io/dgraph/v25/worker"
)

// Bound the first read even on high-degree edges. Larger limits use the ordinary plan.
const filterPageSize = 128

// A literal equality test depends only on the candidate UID at this read timestamp.
// In UID order, no later match can displace an earlier one in the same row.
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

// pageFilteredEdges starts with the first page already read by ProcessGraph.
// Each round sends one edge task for unfinished parents and one filter task for
// the union of their candidates. Neither task fans out per parent.
func (sg *SubGraph) pageFilteredEdges(ctx context.Context, run pageTask) error {
	f := sg.Filters[0]
	rows, candidates := sg.uidMatrix, sg.DestUIDs
	if len(rows) != len(sg.SrcUIDs.Uids) {
		return fmt.Errorf("expected %d UID rows, got %d", len(sg.SrcUIDs.Uids), len(rows))
	}
	sg.uidMatrix = make([]*pb.List, len(rows))
	active := make([]int, len(rows))
	for i := range rows {
		active[i] = i
		sg.uidMatrix[i] = &pb.List{}
	}

	// Grow geometrically, then read the tail in one task. This caps round trips
	// even if the predicate is very selective or never matches.
	size, skipped := filterPageSize, 0
	for len(candidates.Uids) > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		f.extraUIDs += uint64(len(f.SrcUIDs.GetUids()))
		f.SrcUIDs = candidates
		filter, err := createTaskQuery(ctx, f)
		if err != nil {
			return err
		}
		result, err := run(ctx, filter)
		if err != nil {
			if size == filterPageSize && strings.Contains(err.Error(), worker.ErrNonExistentTabletMessage) {
				f.UnknownAttr = true
				break
			}
			return err
		}
		matches := algo.MergeSorted(result.UidMatrix)
		next := active[:0]
		var after uint64
		for i, row := range rows {
			idx := active[i]
			full := len(row.Uids) == size && size != math.MaxInt32
			var last uint64
			if full {
				last = row.Uids[len(row.Uids)-1]
			}
			algo.IntersectWith(row, matches, row)
			dst := sg.uidMatrix[idx]
			n := min(len(row.Uids), sg.Params.Count-len(dst.Uids))
			dst.Uids = append(dst.Uids, row.Uids[:n]...)
			if full && len(dst.Uids) < sg.Params.Count {
				next = append(next, idx)
				after = last
			}
		}
		active = next
		if len(active) == 0 {
			break
		}

		// A task has a single after cursor. With several parents, keep the
		// batched read and skip their common prefix length before filtering.
		// Once only one remains, seek straight past its last scanned UID.
		skipped += size
		if len(active) == 1 {
			skipped = 0
		} else {
			after = sg.Params.AfterUID
		}
		// With no hits on the first page, try the entire tail next
		// to avoid more round trips for a predicate that never matches.
		if size < 16*filterPageSize && !(size == filterPageSize && len(matches.Uids) == 0) {
			size *= 4
		} else {
			size = math.MaxInt32
		}
		rows, err = sg.readEdgePage(ctx, run, active, after, size, skipped)
		if err != nil {
			return err
		}
		candidates = algo.MergeSorted(rows)
	}
	sg.DestUIDs = algo.MergeSorted(sg.uidMatrix)
	f.DestUIDs = sg.DestUIDs
	return nil
}

func (sg *SubGraph) readEdgePage(ctx context.Context, run pageTask, active []int,
	after uint64, size, skipped int) ([]*pb.List, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	task, err := createTaskQuery(ctx, sg)
	if err != nil {
		return nil, err
	}
	// The already accepted rows are not part of this worker request.
	task.Order = nil
	task.AfterUid = after
	task.First = int32(min(int64(size)+int64(skipped), math.MaxInt32))
	task.UidList = &pb.List{Uids: make([]uint64, len(active))}
	for i, idx := range active {
		task.UidList.Uids[i] = sg.SrcUIDs.Uids[idx]
	}
	sg.extraUIDs += uint64(len(active))
	page, err := run(ctx, task)
	if err != nil {
		return nil, err
	}
	if len(page.UidMatrix) != len(active) {
		return nil, fmt.Errorf("expected %d UID rows, got %d", len(active), len(page.UidMatrix))
	}
	for _, row := range page.UidMatrix {
		if len(row.Uids) < skipped {
			return nil, fmt.Errorf("UID list shrank while paging at read timestamp %d", sg.ReadTs)
		}
		row.Uids = row.Uids[skipped:]
	}
	return page.UidMatrix, nil
}
