/*
 * SPDX-FileCopyrightText: © 2017-2026 Istari Digital, Inc.
 * SPDX-License-Identifier: Apache-2.0
 */

package zero

import (
	"context"
	"sort"
	"strconv"
	"strings"

	"github.com/dgraph-io/dgraph/v25/protos/pb"
	"github.com/dgraph-io/dgraph/v25/tok/hnsw"
	"github.com/dgraph-io/dgraph/v25/x"
	"github.com/pkg/errors"
)

func dropMatches(drop *pb.TabletDrop, pred string) bool {
	return drop != nil && (drop.All || drop.Predicate == pred ||
		pred == drop.Predicate+hnsw.VecEntry || pred == drop.Predicate+hnsw.VecKeyword ||
		pred == drop.Predicate+hnsw.VecDead)
}

// The root schema is recreated by Alpha as part of drop_all itself.
func retainedTablet(pred string) bool {
	return x.ParseNamespace(pred) == x.RootNamespace && x.IsPreDefinedPredicate(pred)
}

func (s *Server) tabletRoutingState(pred string) (*pb.Tablet, uint64, bool) {
	s.RLock()
	defer s.RUnlock()
	return s.servingTablet(pred), s.state.Counter, dropMatches(s.state.TabletDrop, pred)
}

// applyTabletDrop is called only from the Zero Raft apply loop, with the
// membership lock held. The pending transition survives a leader change.
func (n *node) applyTabletDrop(req *pb.TabletDrop) error {
	state := n.server.state
	pending := state.TabletDrop
	if req.Finish {
		if pending == nil || pending.Fence != req.Fence ||
			pending.All != req.All || pending.Predicate != req.Predicate {
			return errors.New("tablet drop has changed")
		}
		for _, group := range state.Groups {
			if pending.All {
				for pred := range group.Tablets {
					if !retainedTablet(pred) {
						delete(group.Tablets, pred)
					}
				}
			} else {
				for _, pred := range []string{pending.Predicate, pending.Predicate + hnsw.VecEntry,
					pending.Predicate + hnsw.VecKeyword, pending.Predicate + hnsw.VecDead} {
					delete(group.Tablets, pred)
				}
			}
		}
		state.TabletDrop = nil
		state.LastTabletDrop = state.Counter
		n.regenerateChecksum()
		return nil
	}
	if pending != nil {
		return errors.New("another tablet drop is in progress")
	}
	state.TabletDrop = &pb.TabletDrop{
		Predicate: req.Predicate, All: req.All, StartTs: req.StartTs, Fence: state.Counter,
	}
	return nil
}

func (s *Server) DropTablet(ctx context.Context, req *pb.TabletDrop) (*pb.Status, error) {
	resp := &pb.Status{}
	if req == nil || req.Finish || req.Fence != 0 || req.StartTs == 0 ||
		(req.All == (req.Predicate != "")) {
		return resp, errors.New("invalid tablet drop request")
	}
	if !req.All {
		namespace, attr, ok := strings.Cut(req.Predicate, x.NsSeparator)
		_, err := strconv.ParseUint(namespace, 16, 64)
		if !ok || attr == "" || err != nil {
			return resp, errors.New("invalid namespaced predicate")
		}
		if x.IsPreDefinedPredicate(req.Predicate) {
			return resp, errors.New("cannot drop a built-in tablet")
		}
	}
	return resp, s.dropTablet(ctx, req)
}

// Serialize retiring tablets with tablet moves and other drops. After a
// successful begin, failure leaves the operation pending for a retry of the
// original Alter request on the current or a new Zero leader. Retrying via
// Alter also runs its backup/ACL/GraphQL post-drop steps.
func (s *Server) dropTablet(ctx context.Context, req *pb.TabletDrop) error {
	select {
	case s.moveOngoing <- struct{}{}:
		defer func() { <-s.moveOngoing }()
	case <-ctx.Done():
		return ctx.Err()
	}
	state, err := s.latestMembershipState(ctx)
	if err != nil {
		return err
	}
	pending := state.TabletDrop
	if pending == nil {
		if !req.All {
			found := false
			for _, group := range state.Groups {
				for _, pred := range []string{req.Predicate, req.Predicate + hnsw.VecEntry,
					req.Predicate + hnsw.VecKeyword, req.Predicate + hnsw.VecDead} {
					if group.Tablets[pred] != nil {
						found = true
						break
					}
				}
			}
			if !found {
				return nil
			}
		}
		if err := s.Node.proposeAndWait(ctx, &pb.ZeroProposal{TabletDrop: req}); err != nil {
			return err
		}
		state, err = s.latestMembershipState(ctx)
		if err != nil {
			return err
		}
		pending = state.TabletDrop
	} else if pending.All != req.All || pending.Predicate != req.Predicate {
		return errors.New("another tablet drop is in progress")
	}
	if pending == nil {
		return errors.New("tablet drop is missing from membership")
	}

	// Fence every group, including possible destinations of a move begun
	// before a Zero election. Clean the owner last, and for drop_all keep
	// the ACL/root group until the other groups acknowledge. This reduces
	// partial application if another group is unavailable.
	gids := make([]uint32, 0, len(state.Groups))
	for gid := range state.Groups {
		gids = append(gids, gid)
	}
	last := uint32(1)
	if !pending.All {
		if tab := s.ServingTablet(pending.Predicate); tab != nil {
			last = tab.GroupId
		}
	}
	sort.Slice(gids, func(i, j int) bool {
		if gids[i] == last || gids[j] == last {
			return gids[j] == last && gids[i] != last
		}
		return gids[i] < gids[j]
	})
	for _, gid := range gids {
		m := &pb.Mutations{
			GroupId: gid, StartTs: pending.StartTs, TabletDropFence: pending.Fence,
		}
		if pending.All {
			m.DropOp = pb.Mutations_ALL
		} else {
			m.Edges = []*pb.DirectedEdge{{
				Attr: pending.Predicate, Op: pb.DirectedEdge_DEL, Value: []byte(x.Star),
			}}
		}
		pl := s.Leader(gid)
		if pl == nil {
			return errors.Errorf("no leader available for group %d", gid)
		}
		if _, err := pb.NewWorkerClient(pl.Get()).Mutate(ctx, m); err != nil {
			return errors.Wrapf(err, "dropping tablets in group %d", gid)
		}
	}
	return s.Node.proposeAndWait(ctx, &pb.ZeroProposal{TabletDrop: &pb.TabletDrop{
		Predicate: pending.Predicate, All: pending.All, Fence: pending.Fence, Finish: true,
	}})
}
