/*
 * SPDX-FileCopyrightText: © 2017-2026 Istari Digital, Inc.
 * SPDX-License-Identifier: Apache-2.0
 */

package worker

import (
	"context"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dgraph-io/badger/v4"
	"github.com/dgraph-io/dgraph/v25/posting"
	"github.com/dgraph-io/dgraph/v25/protos/pb"
	"github.com/dgraph-io/dgraph/v25/schema"
	"github.com/dgraph-io/dgraph/v25/types"
	"github.com/dgraph-io/dgraph/v25/x"
)

func TestReverseEdge(t *testing.T) {
	dir, err := os.MkdirTemp("", "storetest_")
	x.Check(err)
	defer os.RemoveAll(dir)

	opt := badger.DefaultOptions(dir)
	ps, err := badger.OpenManaged(opt)
	x.Check(err)
	pstore = ps
	// Not using posting list cache
	posting.Init(ps, 0, false)
	Init(ps)
	err = schema.ParseBytes([]byte("revc: [uid] @reverse @count ."), 1)
	require.NoError(t, err)

	ctx := context.Background()
	txn := posting.Oracle().RegisterStartTs(5)
	attr := x.AttrInRootNamespace("revc")

	edge := &pb.DirectedEdge{
		ValueId: 2,
		Attr:    attr,
		Entity:  1,
		Op:      pb.DirectedEdge_DEL,
	}

	x.Check(runMutation(ctx, edge, txn))
	x.Check(runMutation(ctx, edge, txn))

	pl, err := txn.Get(x.DataKey(attr, 1))
	require.NoError(t, err)
	pl.RLock()
	c := pl.GetLength(5)
	pl.RUnlock()
	require.Equal(t, 0, c)
}

func TestReverseEdgeSetDel(t *testing.T) {
	dir, err := os.MkdirTemp("", "storetest_")
	x.Check(err)
	defer os.RemoveAll(dir)

	opt := badger.DefaultOptions(dir)
	ps, err := badger.OpenManaged(opt)
	x.Check(err)
	pstore = ps
	// Not using posting list cache
	posting.Init(ps, 0, false)
	Init(ps)
	err = schema.ParseBytes([]byte("revc: [uid] @reverse @count ."), 1)
	require.NoError(t, err)

	ctx := context.Background()
	txn := posting.Oracle().RegisterStartTs(5)
	attr := x.AttrInRootNamespace("revc")

	edgeDel := &pb.DirectedEdge{
		ValueId: 2,
		Attr:    attr,
		Entity:  3,
		Op:      pb.DirectedEdge_DEL,
	}

	edgeSet1 := &pb.DirectedEdge{
		ValueId: 2,
		Attr:    attr,
		Entity:  1,
		Op:      pb.DirectedEdge_SET,
	}

	edgeSet2 := &pb.DirectedEdge{
		ValueId: 2,
		Attr:    attr,
		Entity:  3,
		Op:      pb.DirectedEdge_SET,
	}

	edgeSet3 := &pb.DirectedEdge{
		ValueId: 2,
		Attr:    attr,
		Entity:  4,
		Op:      pb.DirectedEdge_SET,
	}

	x.Check(runMutation(ctx, edgeSet1, txn))
	x.Check(runMutation(ctx, edgeSet2, txn))
	x.Check(runMutation(ctx, edgeSet3, txn))
	x.Check(runMutation(ctx, edgeDel, txn))

	pl, err := txn.Get(x.ReverseKey(attr, 2))
	require.NoError(t, err)
	pl.RLock()
	c := pl.GetLength(5)
	pl.RUnlock()
	require.Equal(t, 2, c)
}

// A count-indexed scalar must keep its value, length and count index right when the committed value is
// overwritten or deleted by later transactions.
func TestCountScalarAcrossTxns(t *testing.T) {
	dir, err := os.MkdirTemp("", "storetest_")
	x.Check(err)
	defer os.RemoveAll(dir)

	ps, err := badger.OpenManaged(badger.DefaultOptions(dir))
	x.Check(err)
	pstore = ps
	posting.Init(ps, 0, false)
	Init(ps)

	// Each string is one transaction: "+a" sets "a" and "-a" deletes it.
	tests := []struct {
		txns []string
		want string
	}{
		{[]string{"+a", "-a"}, ""},
		{[]string{"+a", "+b"}, "b"},
		{[]string{"+a", "+b", "-b"}, ""},
		{[]string{"+a", "+b", "-b", "+b"}, "b"},
		{[]string{"+a", "-a +a"}, "a"},
		{[]string{"+a", "+b -b"}, ""},
		{[]string{"+a", "+b -b +b"}, "b"},
		{[]string{"+a", "+b +c -c"}, ""},
	}
	ctx := context.Background()
	for i, tc := range tests {
		t.Run(strings.Join(tc.txns, ", "), func(t *testing.T) {
			require.NoError(t, ps.DropAll())
			posting.ResetCache()
			require.NoError(t, schema.ParseBytes([]byte("countname: string @count ."), 1))
			attr := x.AttrInRootNamespace("countname")

			ts := uint64(1000 * (i + 1))
			for _, ops := range tc.txns {
				ts += 10
				txn := posting.Oracle().RegisterStartTs(ts)
				for _, op := range strings.Fields(ops) {
					edge := &pb.DirectedEdge{Value: []byte(op[1:]), ValueType: pb.Posting_STRING,
						Attr: attr, Entity: 1, Op: pb.DirectedEdge_SET}
					if op[0] == '-' {
						edge.Op = pb.DirectedEdge_DEL
					}
					require.NoError(t, runMutation(ctx, edge, txn))
					txn.Update()
				}
				txn.UpdateCachedKeys(ts + 1)
				writer := posting.NewTxnWriter(ps)
				require.NoError(t, txn.CommitToDisk(writer, ts+1))
				require.NoError(t, writer.Flush())
				posting.ResetCache()
			}

			l, err := posting.GetNoStore(x.DataKey(attr, 1), ts+2)
			require.NoError(t, err)
			vals, err := l.AllValues(ts + 2)
			require.NoError(t, err)
			var got string
			for _, v := range vals {
				got += string(v.Value.([]byte))
			}
			require.Equal(t, tc.want, got)

			cl, err := posting.GetNoStore(x.CountKey(attr, 1, false), ts+2)
			require.NoError(t, err)
			counted, err := cl.Uids(posting.ListOptions{ReadTs: ts + 2})
			require.NoError(t, err)
			if tc.want == "" {
				require.Empty(t, counted.Uids)
			} else {
				require.Equal(t, []uint64{1}, counted.Uids)
			}
		})
	}
}

func TestConvertEdgeType(t *testing.T) {
	var testEdges = []struct {
		input     *pb.DirectedEdge
		to        types.TypeID
		expectErr bool
		output    *pb.DirectedEdge
	}{
		{
			input: &pb.DirectedEdge{
				Value: []byte("set edge"),
				Attr:  x.AttrInRootNamespace("name"),
			},
			to:        types.StringID,
			expectErr: false,
			output: &pb.DirectedEdge{
				Value:     []byte("set edge"),
				Attr:      x.AttrInRootNamespace("name"),
				ValueType: 9,
			},
		},
		{
			input: &pb.DirectedEdge{
				Value: []byte("set edge"),
				Attr:  x.NamespaceAttr(0xf2, "name"),
				Op:    pb.DirectedEdge_DEL,
			},
			to:        types.StringID,
			expectErr: false,
			output: &pb.DirectedEdge{
				Value:     []byte("set edge"),
				Attr:      x.NamespaceAttr(0xf2, "name"),
				Op:        pb.DirectedEdge_DEL,
				ValueType: 9,
			},
		},
		{
			input: &pb.DirectedEdge{
				ValueId: 123,
				Attr:    x.AttrInRootNamespace("name"),
			},
			to:        types.StringID,
			expectErr: true,
		},
		{
			input: &pb.DirectedEdge{
				Value: []byte("set edge"),
				Attr:  x.AttrInRootNamespace("name"),
			},
			to:        types.UidID,
			expectErr: true,
		},
	}

	for _, testEdge := range testEdges {
		err := ValidateAndConvert(testEdge.input,
			&pb.SchemaUpdate{
				ValueType: pb.Posting_ValType(testEdge.to),
			})
		if testEdge.expectErr {
			require.Error(t, err)
		} else {
			require.NoError(t, err)
			require.True(t, reflect.DeepEqual(testEdge.input, testEdge.output))
		}
	}

}

func TestValidateEdgeTypeError(t *testing.T) {
	edge := &pb.DirectedEdge{
		Value: []byte("set edge"),
		Attr:  x.AttrInRootNamespace("name"),
	}

	err := ValidateAndConvert(edge,
		&pb.SchemaUpdate{
			ValueType: pb.Posting_ValType(types.DateTimeID),
		})
	require.Error(t, err)
}

func TestTypeSanityCheck(t *testing.T) {
	// Empty field name check.
	typeDef := &pb.TypeUpdate{
		Fields: []*pb.SchemaUpdate{
			{
				Predicate: x.AttrInRootNamespace(""),
			},
		},
	}
	err := typeSanityCheck(typeDef)
	require.Error(t, err)
	require.Contains(t, err.Error(), "Field in type definition must have a name")

	// Object type without object name.
	typeDef = &pb.TypeUpdate{
		Fields: []*pb.SchemaUpdate{
			{
				Predicate: x.AttrInRootNamespace("name"),
				ValueType: pb.Posting_OBJECT,
			},
		},
	}
	err = typeSanityCheck(typeDef)
	require.Error(t, err)
	require.Contains(t, err.Error(), "Field with value type OBJECT must specify the name")

	// Field with directive.
	typeDef = &pb.TypeUpdate{
		Fields: []*pb.SchemaUpdate{
			{
				Predicate: x.AttrInRootNamespace("name"),
				Directive: pb.SchemaUpdate_REVERSE,
			},
		},
	}
	err = typeSanityCheck(typeDef)
	require.Error(t, err)
	require.Contains(t, err.Error(), "Field in type definition cannot have a directive")

	// Field with tokenizer.
	typeDef = &pb.TypeUpdate{
		Fields: []*pb.SchemaUpdate{
			{
				Predicate: x.AttrInRootNamespace("name"),
				Tokenizer: []string{"int"},
			},
		},
	}
	err = typeSanityCheck(typeDef)
	require.Error(t, err)
	require.Contains(t, err.Error(), "Field in type definition cannot have tokenizers")
}
