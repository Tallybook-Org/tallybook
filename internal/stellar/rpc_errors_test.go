package stellar

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// rpcFailureCases are the ways a call can fail at the RPC boundary. The
// bodies are deliberately synthetic protocol failures, not recordings.
var rpcFailureCases = []struct {
	name      string
	status    int
	body      string
	cancelled bool
	wantMsg   string
	wantCode  int // non-zero when the error must wrap *RPCError
	wantIs    error
}{
	{
		name:     "rpc error",
		status:   http.StatusOK,
		body:     `{"jsonrpc":"2.0","id":1,"error":{"code":-32602,"message":"invalid params"}}`,
		wantMsg:  "invalid params",
		wantCode: -32602,
	},
	{name: "http status", status: http.StatusBadGateway, body: "upstream down", wantMsg: "unexpected HTTP status 502"},
	{name: "malformed envelope", status: http.StatusOK, body: "{", wantMsg: "decode response envelope"},
	{name: "malformed result", status: http.StatusOK, body: `{"jsonrpc":"2.0","id":1,"result":"nope"}`, wantMsg: "decode result"},
	{name: "cancelled context", status: http.StatusOK, body: "{}", cancelled: true, wantMsg: "request failed", wantIs: context.Canceled},
}

func testRPCFailures(t *testing.T, method string, invoke func(context.Context, *Client) (gotResult bool, err error)) {
	t.Helper()
	for _, tt := range rpcFailureCases {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.status)
				_, _ = io.WriteString(w, tt.body)
			}))
			defer srv.Close()

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tt.cancelled {
				cancel()
			}

			gotResult, err := invoke(ctx, NewClient(srv.URL, nil))
			if err == nil {
				t.Fatalf("%s returned nil error", method)
			}
			if gotResult {
				t.Errorf("%s returned a non-nil result alongside an error", method)
			}
			for _, want := range []string{method, tt.wantMsg} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q does not contain %q", err, want)
				}
			}
			if tt.wantCode != 0 {
				var rpcErr *RPCError
				if !errors.As(err, &rpcErr) {
					t.Fatalf("error %v is not an *RPCError", err)
				}
				if rpcErr.Code != tt.wantCode {
					t.Errorf("Code = %d, want %d", rpcErr.Code, tt.wantCode)
				}
			}
			if tt.wantIs != nil && !errors.Is(err, tt.wantIs) {
				t.Errorf("errors.Is(%v, %v) = false", err, tt.wantIs)
			}
		})
	}
}

func TestClient_GetEvents_Errors(t *testing.T) {
	testRPCFailures(t, "getEvents", func(ctx context.Context, c *Client) (bool, error) {
		result, err := c.GetEvents(ctx, GetEventsParams{StartLedger: 1})
		return result != nil, err
	})
}

func TestClient_SimulateTransaction_Errors(t *testing.T) {
	testRPCFailures(t, "simulateTransaction", func(ctx context.Context, c *Client) (bool, error) {
		result, err := c.SimulateTransaction(ctx, SimulateTransactionParams{Transaction: "AAAA"})
		return result != nil, err
	})
}
