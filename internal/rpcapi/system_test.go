package rpcapi_test

import (
	"net/http/httptest"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/rpcapi"
	letterativ1 "github.com/letterati/letterati/rpc/letterati/v1"
	"github.com/letterati/letterati/rpc/letterati/v1/letterativ1connect"
)

func TestWatchAnswersAtOnceAndBeats(t *testing.T) {
	start := time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)
	clk := clock.NewFake(start)
	srv := httptest.NewServer(rpcapi.Handler(rpcapi.Options{Clock: clk, Version: "v1", StartedAt: start}))
	defer srv.Close()
	stream, err := letterativ1connect.NewSystemServiceClient(srv.Client(), srv.URL+rpcapi.Prefix).
		Watch(t.Context(), connect.NewRequest(&letterativ1.WatchRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stream.Close() }()
	if !stream.Receive() {
		t.Fatalf("no first message: %v", stream.Err())
	}
	if m := stream.Msg(); m.GetVersion() != "v1" || !m.GetStartedAt().AsTime().Equal(start) {
		t.Errorf("got %v", m)
	}
	for clk.Waiters() == 0 {
		time.Sleep(time.Millisecond)
	}
	clk.Advance(15 * time.Second)
	if !stream.Receive() {
		t.Fatalf("no heartbeat: %v", stream.Err())
	}
}
