package stellar

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stellar/go-stellar-sdk/xdr"
)

// validSourceAccount is a well-formed G... address used as a placeholder
// source account in SimulateCall tests. The RPC node never checks whether it
// is funded for a simulation-only call; any structurally valid address works.
const validSourceAccount = "GDOLCHAOYP63BEHGAUJJS5IVQNUXLPBWCHO2HZRBTZRU52XBMW2TRJLM"

// validContractID is a well-formed C... contract address.
const validContractID = "CDLZFC3SYJYDZT7K67VZ75HPJVIEUVNIXF47ZG2FB2RMQQVU2HHGCYSC"

func TestSimulateCall_BadSourceAccount(t *testing.T) {
	// muxedAccount fails for a string that is not a valid G... address.
	client := NewClient("http://localhost:1", nil)
	_, err := SimulateCall(context.Background(), client, "not-a-stellar-address", validContractID, "fn", nil)
	if err == nil {
		t.Fatal("SimulateCall returned nil error for a bad source account, want error")
	}
	if !strings.Contains(err.Error(), "stellar:") {
		t.Errorf("error = %v, want it to carry a 'stellar:' prefix", err)
	}
}

func TestSimulateCall_BadContractID(t *testing.T) {
	// buildContractCallOperation fails for a string that is not a valid C...
	// contract address.
	client := NewClient("http://localhost:1", nil)
	_, err := SimulateCall(context.Background(), client, validSourceAccount, "not-a-contract-id", "fn", nil)
	if err == nil {
		t.Fatal("SimulateCall returned nil error for a bad contract ID, want error")
	}
	if !strings.Contains(err.Error(), "stellar:") {
		t.Errorf("error = %v, want it to carry a 'stellar:' prefix", err)
	}
}

func TestSimulateCall_ErrorBranches(t *testing.T) {
	// Each sub-test exercises one error branch of SimulateCall that follows a
	// successful muxedAccount + buildContractCallOperation + marshalUnsignedEnvelope
	// call. The RPC boundary is mocked with a fixture-backed httptest server
	// (the same approach rpc_test.go uses for the whole package).
	tests := []struct {
		name        string
		fixture     string
		wantErrText string
		wantErrAs   any
	}{
		{
			name:        "RPC-level error from simulateTransaction",
			fixture:     "simulate_rpc_error",
			wantErrText: "stellar: simulate fn",
		},
		{
			name:      "simulation error field set",
			fixture:   "simulate_simulation_error",
			wantErrAs: new(*ErrSimulationFailed),
		},
		{
			name:        "empty results slice",
			fixture:     "simulate_no_results",
			wantErrText: "no results",
		},
		{
			name:        "invalid XDR in result",
			fixture:     "simulate_bad_xdr",
			wantErrText: "stellar:",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, stop := exampleFixtureClient(tt.fixture)
			defer stop()

			_, err := SimulateCall(context.Background(), client, validSourceAccount, validContractID, "fn", []xdr.ScVal{})
			if err == nil {
				t.Fatalf("SimulateCall returned nil error, want error (fixture %q)", tt.fixture)
			}

			if tt.wantErrAs != nil {
				// Caller asked for an errors.As match.
				switch target := tt.wantErrAs.(type) {
				case **ErrSimulationFailed:
					var e *ErrSimulationFailed
					if !errors.As(err, &e) {
						t.Errorf("error = %v, want it to wrap *ErrSimulationFailed", err)
					}
					_ = target
				}
				return
			}

			if tt.wantErrText != "" && !strings.Contains(err.Error(), tt.wantErrText) {
				t.Errorf("error = %v, want it to contain %q", err, tt.wantErrText)
			}
		})
	}
}
