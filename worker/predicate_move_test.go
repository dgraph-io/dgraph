/*
 * SPDX-FileCopyrightText: © 2017-2026 Istari Digital, Inc.
 * SPDX-License-Identifier: Apache-2.0
 */

package worker

import (
	"context"
	"errors"
	"io"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/proto"

	"github.com/dgraph-io/badger/v4"
	bpb "github.com/dgraph-io/badger/v4/pb"
	"github.com/dgraph-io/dgo/v250/protos/api"
	"github.com/dgraph-io/dgraph/v25/codec"
	"github.com/dgraph-io/dgraph/v25/protos/pb"
	"github.com/dgraph-io/dgraph/v25/x"
	"github.com/dgraph-io/ristretto/v2/z"
)

type predicateMoveRecorder struct {
	pb.WorkerClient
	pb.Worker_ReceivePredicateClient
	ctx    context.Context
	kvs    []*bpb.KV
	closed bool
}

func (r *predicateMoveRecorder) ReceivePredicate(ctx context.Context,
	_ ...grpc.CallOption) (pb.Worker_ReceivePredicateClient, error) {
	r.ctx = ctx
	return r, nil
}

func (r *predicateMoveRecorder) Context() context.Context { return r.ctx }

func (r *predicateMoveRecorder) Send(batch *pb.KVS) error {
	list, err := badger.BufferToKVList(z.NewBufferSlice(batch.Data))
	if err != nil {
		return err
	}
	r.kvs = append(r.kvs, list.Kv...)
	return nil
}

func (r *predicateMoveRecorder) CloseAndRecv() (*api.Payload, error) {
	r.closed = true
	return &api.Payload{Data: []byte(strconv.Itoa(len(r.kvs)))}, nil
}

func TestSendPredicateStream(t *testing.T) {
	db := newStreamTestDB(t)
	for _, tc := range []struct {
		name    string
		missing uint64
	}{
		{"healthy", 0},
		{"missing_middle", 100},
	} {
		t.Run(tc.name, func(t *testing.T) {
			attr := x.AttrInRootNamespace(tc.name)
			writeStreamTestPredicate(t, db, attr, tc.missing)
			req := &pb.MovePredicatePayload{Predicate: attr, TxnTs: 20}
			rec := new(predicateMoveRecorder)
			err := sendPredicateStream(t.Context(), req, rec)

			// The RPC was already open and the schema was sent before rolling up the list.
			require.NotEmpty(t, rec.kvs)
			require.Equal(t, x.SchemaKey(attr), rec.kvs[0].Key)
			if tc.missing != 0 {
				require.ErrorIs(t, err, badger.ErrKeyNotFound)
				require.False(t, rec.closed)
				require.ErrorIs(t, rec.ctx.Err(), context.Canceled)
				require.NoError(t, t.Context().Err())
				return
			}
			require.NoError(t, err)
			require.True(t, rec.closed)
			lists := make(map[string]*pb.PostingList)
			for _, kv := range rec.kvs[1:] {
				require.Equal(t, req.TxnTs, kv.Version)
				pl := new(pb.PostingList)
				require.NoError(t, proto.Unmarshal(kv.Value, pl))
				lists[string(kv.Key)] = pl
			}
			parent := x.DataKey(attr, 11)
			splits := lists[string(parent)].GetSplits()
			require.Equal(t, []uint64{1, 100, 200}, splits)
			var uids []uint64
			for _, start := range splits {
				key, err := x.SplitKey(parent, start)
				require.NoError(t, err)
				uids = append(uids, codec.Decode(lists[string(key)].GetPack(), 0)...)
			}
			require.Equal(t, []uint64{2, 3, 100, 101, 200, 201}, uids)
			require.Equal(t, []uint64{42}, codec.Decode(lists[string(x.DataKey(attr, 12))].GetPack(), 0))
		})
	}
}

type predicateMoveReceiver struct {
	pb.Worker_ReceivePredicateServer
	ctx     context.Context
	batch   *pb.KVS
	recvErr error
	ack     string
}

func (r *predicateMoveReceiver) Context() context.Context { return r.ctx }

func (r *predicateMoveReceiver) Recv() (*pb.KVS, error) {
	if r.batch == nil {
		return nil, r.recvErr
	}
	batch := r.batch
	r.batch = nil
	return batch, nil
}

func (r *predicateMoveReceiver) SendAndClose(payload *api.Payload) error {
	r.ack = string(payload.Data)
	return nil
}

func TestReceivePredicateStream(t *testing.T) {
	buf := z.NewBuffer(1024, t.Name())
	defer func() { require.NoError(t, buf.Release()) }()
	badger.KVToBuffer(&bpb.KV{Key: []byte("key")}, buf)
	proposalErr := errors.New("proposal failed")
	for _, tc := range []struct {
		name                                   string
		recvErr, applyErr, wantErr, wantCtxErr error
		wantAck                                string
	}{
		{"success", io.EOF, nil, nil, nil, "1"},
		{"proposal_failed", io.EOF, proposalErr, proposalErr, nil, ""},
		{"aborted", io.ErrUnexpectedEOF, nil, io.ErrUnexpectedEOF, context.Canceled, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stream := &predicateMoveReceiver{
				ctx: t.Context(), batch: &pb.KVS{Data: buf.Bytes()}, recvErr: tc.recvErr,
			}
			done := make(chan error, 1)
			err := receivePredicateStream(stream, func(ctx context.Context, kvs chan *pb.KVS) error {
				for range kvs {
				}
				done <- ctx.Err()
				return tc.applyErr
			})
			require.ErrorIs(t, err, tc.wantErr)
			require.Equal(t, tc.wantAck, stream.ack)
			select {
			case ctxErr := <-done:
				require.ErrorIs(t, ctxErr, tc.wantCtxErr)
			default:
				t.Fatal("receiver returned before the consumer finished")
			}
		})
	}
}
