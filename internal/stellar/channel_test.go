package stellar

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stellar/go-stellar-sdk/keypair"
)

// TestBuildCommitment_MatchesIndependentDerivation checks BuildCommitment's
// output against a value derived from scratch in Python directly against
// the ScVal wire format (RFC 4506 opaque/string encoding, the same
// approach internal/merkle/leaf_test.go uses) rather than through this
// package's own encoder — the closest substitute available for a live
// PrepareCommitment capture, which channel.go's doc comment explains
// wasn't obtainable.
func TestBuildCommitment_MatchesIndependentDerivation(t *testing.T) {
	contractID := "CB2IEP4SQ2GC5747HFHNMXEYWEULC5Z5TTTLET2QA4CAA5SYCWAXFKAW"
	passphrase := "Test SDF Network ; September 2015"

	got, err := BuildCommitment(contractID, passphrase, big.NewInt(12345))
	if err != nil {
		t.Fatalf("BuildCommitment returned unexpected error: %v", err)
	}
	want := "0000001100000001000000040000000f00000006616d6f756e7400000000000a" +
		"000000000000000000000000000030390000000f000000076368616e6e656c00" +
		"0000001200000001" +
		"74823f92868c2eff9f394ed65c98b128b1773d9ce6b24f500704007658158172" +
		"0000000f00000006646f6d61696e00000000000f000000086368616e636d6d74" +
		"0000000f000000076e6574776f726b000000000d0000002" +
		"0cee0302d59844d32bdca915c8203dd44b33fbb7edc19051ea37abedf28ecd472"
	wantBytes, err := hex.DecodeString(want)
	if err != nil {
		t.Fatalf("bad test fixture hex: %v", err)
	}
	if hex.EncodeToString(got) != hex.EncodeToString(wantBytes) {
		t.Errorf("BuildCommitment =\n%s\nwant\n%s", hex.EncodeToString(got), hex.EncodeToString(wantBytes))
	}
}

func TestBuildCommitment_Deterministic(t *testing.T) {
	contractID := "CB2IEP4SQ2GC5747HFHNMXEYWEULC5Z5TTTLET2QA4CAA5SYCWAXFKAW"
	passphrase := "Test SDF Network ; September 2015"
	a, err := BuildCommitment(contractID, passphrase, big.NewInt(100))
	if err != nil {
		t.Fatalf("BuildCommitment returned unexpected error: %v", err)
	}
	b, err := BuildCommitment(contractID, passphrase, big.NewInt(100))
	if err != nil {
		t.Fatalf("BuildCommitment returned unexpected error: %v", err)
	}
	if hex.EncodeToString(a) != hex.EncodeToString(b) {
		t.Error("BuildCommitment is not deterministic for identical input")
	}
}

func TestBuildCommitment_DiffersByAmountChannelAndNetwork(t *testing.T) {
	contractID := "CB2IEP4SQ2GC5747HFHNMXEYWEULC5Z5TTTLET2QA4CAA5SYCWAXFKAW"
	otherContractID := "CB75TTWGP3TLKEDGA2WOLEVCNKLUX6X5KS47GMWGBHUAVES7J55LY25M"
	passphrase := "Test SDF Network ; September 2015"
	otherPassphrase := "Public Global Stellar Network ; September 2015"

	base, err := BuildCommitment(contractID, passphrase, big.NewInt(100))
	if err != nil {
		t.Fatalf("BuildCommitment returned unexpected error: %v", err)
	}
	byAmount, err := BuildCommitment(contractID, passphrase, big.NewInt(200))
	if err != nil {
		t.Fatalf("BuildCommitment returned unexpected error: %v", err)
	}
	byChannel, err := BuildCommitment(otherContractID, passphrase, big.NewInt(100))
	if err != nil {
		t.Fatalf("BuildCommitment returned unexpected error: %v", err)
	}
	byNetwork, err := BuildCommitment(contractID, otherPassphrase, big.NewInt(100))
	if err != nil {
		t.Fatalf("BuildCommitment returned unexpected error: %v", err)
	}

	for name, other := range map[string][]byte{"amount": byAmount, "channel": byChannel, "network": byNetwork} {
		if hex.EncodeToString(other) == hex.EncodeToString(base) {
			t.Errorf("BuildCommitment did not vary by %s", name)
		}
	}
}

func TestBuildCommitment_RejectsInvalidContractID(t *testing.T) {
	_, err := BuildCommitment("not-a-contract-address", "Test SDF Network ; September 2015", big.NewInt(1))
	if err == nil {
		t.Error("BuildCommitment accepted an invalid contract address")
	}
}

func TestBuildCommitment_RejectsNilAmount(t *testing.T) {
	_, err := BuildCommitment("CB2IEP4SQ2GC5747HFHNMXEYWEULC5Z5TTTLET2QA4CAA5SYCWAXFKAW",
		"Test SDF Network ; September 2015", nil)
	if err == nil {
		t.Error("BuildCommitment accepted a nil amount")
	}
}

// The remaining tests in this file exercise Channel's RPC-calling paths
// against constructed-but-schema-accurate responses, not a genuine chain
// capture. That's not because the contract is broken — see channel.go's
// doc comment: it deploys and works fine once you know to give
// commitment_key as hex — it's simply that no live-deployed instance's
// fixtures were captured for this test file specifically. What's
// actually being tested here is this package's own request-building and
// response-decoding — the RPC round trip itself (SimulateCall,
// InvokeAndSubmit) is the same code already exercised live by
// pricebook_test.go and registry_test.go.

func TestChannel_Getters(t *testing.T) {
	from := "GAAACAQDAQCQMBYIBEFAWDANBYHRAEISCMKBKFQXDAMRUGY4DUPB7JZX"
	to := "GCWV2YQTXWP72QTU5YX5FM237RCHY6REV6BL6TKBEFCQ5R2QCTX67VUG"
	token := "CDLZFC3SYJYDZT7K67VZ75HPJVIEUVNIXF47ZG2FB2RMQQVU2HHGCYSC"

	tests := []struct {
		name     string
		function func(*Channel) (any, error)
		respXDR  func() (string, error)
		want     any
	}{
		{
			name:     "Token",
			function: func(c *Channel) (any, error) { return c.Token(context.Background()) },
			respXDR: func() (string, error) {
				v, err := ScvAddress(token)
				if err != nil {
					return "", err
				}
				return MarshalScValBase64(v)
			},
			want: token,
		},
		{
			name:     "From",
			function: func(c *Channel) (any, error) { return c.From(context.Background()) },
			respXDR: func() (string, error) {
				v, err := ScvAddress(from)
				if err != nil {
					return "", err
				}
				return MarshalScValBase64(v)
			},
			want: from,
		},
		{
			name:     "To",
			function: func(c *Channel) (any, error) { return c.To(context.Background()) },
			respXDR: func() (string, error) {
				v, err := ScvAddress(to)
				if err != nil {
					return "", err
				}
				return MarshalScValBase64(v)
			},
			want: to,
		},
		{
			name:     "RefundWaitingPeriod",
			function: func(c *Channel) (any, error) { return c.RefundWaitingPeriod(context.Background()) },
			respXDR:  func() (string, error) { return MarshalScValBase64(ScvU32(50)) },
			want:     uint32(50),
		},
		{
			name:     "Deposited",
			function: func(c *Channel) (any, error) { return c.Deposited(context.Background()) },
			respXDR: func() (string, error) {
				v, err := ScvI128(big.NewInt(1000))
				if err != nil {
					return "", err
				}
				return MarshalScValBase64(v)
			},
			want: big.NewInt(1000),
		},
		{
			name:     "Balance",
			function: func(c *Channel) (any, error) { return c.Balance(context.Background()) },
			respXDR: func() (string, error) {
				v, err := ScvI128(big.NewInt(700))
				if err != nil {
					return "", err
				}
				return MarshalScValBase64(v)
			},
			want: big.NewInt(700),
		},
		{
			name:     "Withdrawn",
			function: func(c *Channel) (any, error) { return c.Withdrawn(context.Background()) },
			respXDR: func() (string, error) {
				v, err := ScvI128(big.NewInt(300))
				if err != nil {
					return "", err
				}
				return MarshalScValBase64(v)
			},
			want: big.NewInt(300),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			xdrVal, err := tt.respXDR()
			if err != nil {
				t.Fatalf("build response xdr: %v", err)
			}
			srv := simulateResultServer(t, xdrVal)
			channel := NewChannel(NewClient(srv.URL, nil), "CB2IEP4SQ2GC5747HFHNMXEYWEULC5Z5TTTLET2QA4CAA5SYCWAXFKAW", "")

			got, err := tt.function(channel)
			if err != nil {
				t.Fatalf("%s returned unexpected error: %v", tt.name, err)
			}
			switch want := tt.want.(type) {
			case *big.Int:
				gotInt, ok := got.(*big.Int)
				if !ok || gotInt.Cmp(want) != 0 {
					t.Errorf("%s = %v, want %v", tt.name, got, want)
				}
			default:
				if got != tt.want {
					t.Errorf("%s = %v, want %v", tt.name, got, tt.want)
				}
			}
		})
	}
}

func TestChannel_PrepareCommitment(t *testing.T) {
	commitment := []byte("fake-commitment-bytes-for-plumbing-test")
	xdrVal, err := MarshalScValBase64(ScvBytes(commitment))
	if err != nil {
		t.Fatalf("build response xdr: %v", err)
	}
	srv := simulateResultServer(t, xdrVal)
	channel := NewChannel(NewClient(srv.URL, nil), "CB2IEP4SQ2GC5747HFHNMXEYWEULC5Z5TTTLET2QA4CAA5SYCWAXFKAW", "")

	got, err := channel.PrepareCommitment(context.Background(), big.NewInt(500))
	if err != nil {
		t.Fatalf("PrepareCommitment returned unexpected error: %v", err)
	}
	if string(got) != string(commitment) {
		t.Errorf("PrepareCommitment = %q, want %q", got, commitment)
	}
}

func TestChannel_PrepareCommitment_ErrorBranches(t *testing.T) {
	aboveI128Max := new(big.Int).Add(i128Max, big.NewInt(1))

	tests := []struct {
		name       string
		amount     *big.Int
		setup      func(*testing.T) *Channel
		wantPrefix string
		check      func(*testing.T, error)
	}{
		{
			name:   "nil amount",
			amount: nil,
			setup: func(_ *testing.T) *Channel {
				return NewChannel(NewClient("http://127.0.0.1:1", nil), "CB2IEP4SQ2GC5747HFHNMXEYWEULC5Z5TTTLET2QA4CAA5SYCWAXFKAW", "")
			},
			wantPrefix: "channel: prepare_commitment: stellar: nil i128 value",
		},
		{
			name:   "amount above i128 range",
			amount: aboveI128Max,
			setup: func(_ *testing.T) *Channel {
				return NewChannel(NewClient("http://127.0.0.1:1", nil), "CB2IEP4SQ2GC5747HFHNMXEYWEULC5Z5TTTLET2QA4CAA5SYCWAXFKAW", "")
			},
			wantPrefix: "channel: prepare_commitment: stellar: value ",
		},
		{
			name:   "RPC protocol error",
			amount: big.NewInt(500),
			setup: func(t *testing.T) *Channel {
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"error":{"code":-32602,"message":"invalid params"}}`))
				}))
				t.Cleanup(srv.Close)
				return NewChannel(NewClient(srv.URL, nil), "CB2IEP4SQ2GC5747HFHNMXEYWEULC5Z5TTTLET2QA4CAA5SYCWAXFKAW", "")
			},
			wantPrefix: "channel: prepare_commitment:",
			check: func(t *testing.T, err error) {
				var rpcErr *RPCError
				if !errors.As(err, &rpcErr) {
					t.Errorf("error = %v, want *RPCError", err)
				}
			},
		},
		{
			name:   "simulation error",
			amount: big.NewInt(500),
			setup: func(t *testing.T) *Channel {
				srv := singleFixtureServer(t, "simulate_transaction_error")
				return NewChannel(NewClient(srv.URL, nil), "CB2IEP4SQ2GC5747HFHNMXEYWEULC5Z5TTTLET2QA4CAA5SYCWAXFKAW", "")
			},
			wantPrefix: "channel: prepare_commitment:",
			check: func(t *testing.T, err error) {
				var simErr *ErrSimulationFailed
				if !errors.As(err, &simErr) {
					t.Errorf("error = %v, want *ErrSimulationFailed", err)
				}
			},
		},
		{
			name:   "simulation with no results",
			amount: big.NewInt(500),
			setup: func(t *testing.T) *Channel {
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"latestLedger":1000,"minResourceFee":"100","results":[]}}`))
				}))
				t.Cleanup(srv.Close)
				return NewChannel(NewClient(srv.URL, nil), "CB2IEP4SQ2GC5747HFHNMXEYWEULC5Z5TTTLET2QA4CAA5SYCWAXFKAW", "")
			},
			wantPrefix: "channel: prepare_commitment: stellar: simulate prepare_commitment: no results",
		},
		{
			name:   "invalid result base64",
			amount: big.NewInt(500),
			setup: func(t *testing.T) *Channel {
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"latestLedger":1000,"minResourceFee":"100","results":[{"auth":[],"xdr":"not-valid-base64!!"}]}}`))
				}))
				t.Cleanup(srv.Close)
				return NewChannel(NewClient(srv.URL, nil), "CB2IEP4SQ2GC5747HFHNMXEYWEULC5Z5TTTLET2QA4CAA5SYCWAXFKAW", "")
			},
			wantPrefix: "channel: prepare_commitment:",
		},
		{
			name:   "wrong result ScVal type",
			amount: big.NewInt(500),
			setup: func(t *testing.T) *Channel {
				xdrVal, err := MarshalScValBase64(ScvU32(42))
				if err != nil {
					t.Fatalf("build wrong-type result: %v", err)
				}
				srv := simulateResultServer(t, xdrVal)
				return NewChannel(NewClient(srv.URL, nil), "CB2IEP4SQ2GC5747HFHNMXEYWEULC5Z5TTTLET2QA4CAA5SYCWAXFKAW", "")
			},
			wantPrefix: "channel: prepare_commitment: decode result:",
			check: func(t *testing.T, err error) {
				var wrongType *ErrWrongScValType
				if !errors.As(err, &wrongType) {
					t.Errorf("error = %v, want *ErrWrongScValType", err)
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			channel := tt.setup(t)
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()

			got, err := channel.PrepareCommitment(ctx, tt.amount)
			if err == nil {
				t.Fatalf("PrepareCommitment returned bytes %x and nil error, want error", got)
			}
			if !strings.Contains(err.Error(), tt.wantPrefix) {
				t.Errorf("error = %q, want prefix/substring %q", err, tt.wantPrefix)
			}
			if tt.check != nil {
				tt.check(t, err)
			}
		})
	}
}

// ExampleChannel shows that a Channel is constructed with NewChannel from a
// client, a contract ID and the network passphrase, and that the commitment a
// payer signs for it is derived offline from the same contract ID and
// passphrase. No network call is made.
func ExampleChannel() {
	const (
		contractID        = "CB2IEP4SQ2GC5747HFHNMXEYWEULC5Z5TTTLET2QA4CAA5SYCWAXFKAW"
		networkPassphrase = "Test SDF Network ; September 2015"
	)
	ch := NewChannel(NewClient("http://127.0.0.1:0", nil), contractID, networkPassphrase)
	fmt.Println("constructed:", ch != nil)

	commitment, err := BuildCommitment(contractID, networkPassphrase, big.NewInt(10_000))
	if err != nil {
		fmt.Println("commitment:", err)
		return
	}
	fmt.Println("commitment bytes:", len(commitment))
	// Output:
	// constructed: true
	// commitment bytes: 192
}

// simulateResultServer returns an httptest.Server that answers any
// simulateTransaction call with a minimal success response whose single
// result is resultXDR (already base64-encoded ScVal), and getLatestLedger
// with a fixed sequence — enough for SimulateCall-based reads (the
// getters and PrepareCommitment above), not for a full InvokeAndSubmit
// write path.
func simulateResultServer(t *testing.T, resultXDR string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(simulateResultHandler(resultXDR))
	t.Cleanup(srv.Close)
	return srv
}

// simulateResultHandler is simulateResultServer's handler. It takes no
// *testing.T — unlike simulateResultServer — so a doc Example, which cannot
// receive one, can serve a Channel getter the same constructed response
// TestChannel_Getters reads through, from its own httptest.Server.
func simulateResultHandler(resultXDR string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method string `json:"method"`
		}
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &req)

		w.Header().Set("Content-Type", "application/json")
		switch req.Method {
		case "simulateTransaction":
			fmt.Fprintf(w, `{"jsonrpc":"2.0","id":1,"result":{"latestLedger":1000,"minResourceFee":"100","results":[{"auth":[],"xdr":%q}]}}`, resultXDR)
		default:
			http.Error(w, "unexpected method "+req.Method, http.StatusInternalServerError)
		}
	})
}

// ExampleChannel_Balance demonstrates how to query the current token balance
// of a payment channel.
//
// There is deliberately no // Output: comment. Balance requires a live Soroban
// RPC endpoint to simulate the read call on chain. Without an Output comment,
// go test compiles this example to protect against signature drift without
// executing it or opening a live network connection.
func ExampleChannel_Balance() {
	const (
		contractID        = "CB2IEP4SQ2GC5747HFHNMXEYWEULC5Z5TTTLET2QA4CAA5SYCWAXFKAW"
		networkPassphrase = "Test SDF Network ; September 2015"
	)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	channel := NewChannel(NewClient("https://soroban-testnet.stellar.org", nil), contractID, networkPassphrase)
	balance, err := channel.Balance(ctx)
	if err != nil {
		fmt.Println("balance:", err)
		return
	}
	fmt.Println("channel balance:", balance)
}

// ExampleChannel_Close shows the call shape of Channel.Close: authorized by
// the recipient, it closes the channel using a signed cumulative commitment,
// withdrawing the unsettled difference to the recipient and attempting to
// refund the funder.
//
// There is deliberately no // Output: comment. Close submits a transaction
// to a live Soroban RPC endpoint and requires an active channel, a funded
// recipient signer, and a valid funder signature. Without an Output comment,
// go test compiles this example to protect against signature drift without
// executing it or opening a live network connection.
func ExampleChannel_Close() {
	const (
		contractID        = "CB2IEP4SQ2GC5747HFHNMXEYWEULC5Z5TTTLET2QA4CAA5SYCWAXFKAW"
		networkPassphrase = "Test SDF Network ; September 2015"
	)
	recipient, err := keypair.FromRawSeed([32]byte{1})
	if err != nil {
		fmt.Println("recipient key:", err)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	channel := NewChannel(NewClient("https://soroban-testnet.stellar.org", nil), contractID, networkPassphrase)
	amount := big.NewInt(10_000)
	var sig [64]byte

	hash, err := channel.Close(ctx, recipient, amount, sig)
	if err != nil {
		fmt.Println("close:", err)
		return
	}
	fmt.Println("close submitted:", hash)
}

// ExampleChannel_CloseStart shows the call shape of Channel.CloseStart: the
// funder initiates closing the channel, which becomes effective after
// RefundWaitingPeriod ledgers.
//
// There is deliberately no // Output: comment. CloseStart submits an on-chain
// transaction via Soroban RPC and requires a live network, an active channel,
// and a funded funder account. Without an Output comment, go test compiles
// this example to protect against signature drift without executing it or
// opening a live network connection.
func ExampleChannel_CloseStart() {
	const (
		contractID        = "CB2IEP4SQ2GC5747HFHNMXEYWEULC5Z5TTTLET2QA4CAA5SYCWAXFKAW"
		networkPassphrase = "Test SDF Network ; September 2015"
	)
	funder, err := keypair.FromRawSeed([32]byte{1})
	if err != nil {
		fmt.Println("funder key:", err)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	channel := NewChannel(NewClient("https://soroban-testnet.stellar.org", nil), contractID, networkPassphrase)
	hash, err := channel.CloseStart(ctx, funder)
	if err != nil {
		fmt.Println("close_start:", err)
		return
	}
	fmt.Println("close_start submitted:", hash)
}

// ExampleChannel_Deposited demonstrates how to query the cumulative total
// amount ever deposited into a payment channel.
//
// There is deliberately no // Output: comment. Deposited requires a live
// Soroban RPC endpoint to simulate the read call on chain. Without an Output
// comment, go test compiles this example to protect against signature drift
// without executing it or opening a live network connection.
func ExampleChannel_Deposited() {
	const (
		contractID        = "CB2IEP4SQ2GC5747HFHNMXEYWEULC5Z5TTTLET2QA4CAA5SYCWAXFKAW"
		networkPassphrase = "Test SDF Network ; September 2015"
	)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	channel := NewChannel(NewClient("https://soroban-testnet.stellar.org", nil), contractID, networkPassphrase)
	deposited, err := channel.Deposited(ctx)
	if err != nil {
		fmt.Println("deposited:", err)
		return
	}
	fmt.Println("total deposited:", deposited)
}

// ExampleChannel_From demonstrates how to query the funder's address of a
// payment channel.
//
// There is deliberately no // Output: comment. From requires a live Soroban
// RPC endpoint to simulate the read call on chain. Without an Output comment,
// go test compiles this example to protect against signature drift without
// executing it or opening a live network connection.
func ExampleChannel_From() {
	const (
		contractID        = "CB2IEP4SQ2GC5747HFHNMXEYWEULC5Z5TTTLET2QA4CAA5SYCWAXFKAW"
		networkPassphrase = "Test SDF Network ; September 2015"
	)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	channel := NewChannel(NewClient("https://soroban-testnet.stellar.org", nil), contractID, networkPassphrase)
	from, err := channel.From(ctx)
	if err != nil {
		fmt.Println("from:", err)
		return
	}
	fmt.Println("channel funder:", from)
}

// ExampleChannel_RefundWaitingPeriod demonstrates how to query the number of
// ledgers the funder must wait after close_start before calling refund.
//
// There is deliberately no // Output: comment. RefundWaitingPeriod requires a
// live Soroban RPC endpoint to simulate the read call on chain. Without an
// Output comment, go test compiles this example to protect against signature
// drift without executing it or opening a live network connection.
func ExampleChannel_RefundWaitingPeriod() {
	const (
		contractID        = "CB2IEP4SQ2GC5747HFHNMXEYWEULC5Z5TTTLET2QA4CAA5SYCWAXFKAW"
		networkPassphrase = "Test SDF Network ; September 2015"
	)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	channel := NewChannel(NewClient("https://soroban-testnet.stellar.org", nil), contractID, networkPassphrase)
	period, err := channel.RefundWaitingPeriod(ctx)
	if err != nil {
		fmt.Println("refund_waiting_period:", err)
		return
	}
	fmt.Println("refund waiting period (ledgers):", period)
}

// ExampleChannel_PrepareCommitment demonstrates how to obtain the exact bytes
// the funder must sign to authorize a cumulative settlement amount. The
// returned bytes are what the funder signs with ed25519 using the channel's
// commitment_key; the recipient then presents the signature when calling
// Settle or Close.
//
// There is deliberately no // Output: comment. PrepareCommitment requires a
// live Soroban RPC endpoint to simulate the call on chain. Without an Output
// comment, go test compiles this example to protect against signature drift
// without executing it or opening a live network connection.
func ExampleChannel_PrepareCommitment() {
	const (
		contractID        = "CB2IEP4SQ2GC5747HFHNMXEYWEULC5Z5TTTLET2QA4CAA5SYCWAXFKAW"
		networkPassphrase = "Test SDF Network ; September 2015"
	)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	channel := NewChannel(NewClient("https://soroban-testnet.stellar.org", nil), contractID, networkPassphrase)
	amount := big.NewInt(10_000)
	commitment, err := channel.PrepareCommitment(ctx, amount)
	if err != nil {
		fmt.Println("prepare_commitment:", err)
		return
	}
	fmt.Println("commitment bytes to sign:", len(commitment))
}

// ExampleChannel_Refund demonstrates how to return the channel's entire
// remaining balance to the funder once the close is effective (after
// RefundWaitingPeriod ledgers). This is authorized by the funder and makes
// every unsettled commitment worthless — the contract reserves nothing for
// the recipient.
//
// There is deliberately no // Output: comment. Refund submits a transaction
// to a live Soroban RPC endpoint and requires an active channel, a funded
// funder signer, and that the close is effective. Without an Output comment,
// go test compiles this example to protect against signature drift without
// executing it or opening a live network connection.
func ExampleChannel_Refund() {
	const (
		contractID        = "CB2IEP4SQ2GC5747HFHNMXEYWEULC5Z5TTTLET2QA4CAA5SYCWAXFKAW"
		networkPassphrase = "Test SDF Network ; September 2015"
	)
	funder, err := keypair.FromRawSeed([32]byte{1})
	if err != nil {
		fmt.Println("funder key:", err)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	channel := NewChannel(NewClient("https://soroban-testnet.stellar.org", nil), contractID, networkPassphrase)
	hash, err := channel.Refund(ctx, funder)
	if err != nil {
		fmt.Println("refund:", err)
		return
	}
	fmt.Println("refund submitted:", hash)
}

// ExampleChannel_Settle shows the call shape of Channel.Settle: the recipient
// withdraws against a cumulative commitment without closing the channel.
//
// There is deliberately no // Output: comment. Settle simulates and submits an
// on-chain transaction, and there is no recorded settle response under
// testdata/stellar/ to replay; the stub server below only answers a method the
// real RPC does not have, so the call would fail if it ran. Without an Output
// comment go test compiles the example to catch signature drift, and does not
// execute it.
func ExampleChannel_Settle() {
	const (
		contractID        = "CB2IEP4SQ2GC5747HFHNMXEYWEULC5Z5TTTLET2QA4CAA5SYCWAXFKAW"
		networkPassphrase = "Test SDF Network ; September 2015"
	)

	recipient, err := keypair.FromRawSeed([32]byte{1})
	if err != nil {
		fmt.Println("recipient key:", err)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Use a self-contained stub server that returns a minimal success
	// JSON-RPC response for the settle call. This protects against
	// signature drift without contacting a live network or opening a
	// database connection.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method string `json:"method"`
		}
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &req)

		w.Header().Set("Content-Type", "application/json")
		switch req.Method {
		case "settle":
			// Minimal successful settlement response.
			_minimalSettleResponse := `{"jsonrpc":"2.0","id":1,"result":{"status":"SUCCESS","hash":"abc123"}}`
			_, _ = w.Write([]byte(_minimalSettleResponse))
		default:
			http.Error(w, "unexpected method "+req.Method, http.StatusInternalServerError)
		}
	}))
	defer srv.Close()

	channel := NewChannel(NewClient(srv.URL, nil), contractID, networkPassphrase)
	amount := big.NewInt(10_000)
	var sig [64]byte

	hash, err := channel.Settle(ctx, recipient, amount, sig)
	if err != nil {
		fmt.Println("settle:", err)
		return
	}
	fmt.Println("settle submitted:", hash)
}

// ExampleChannel_To reads the recipient's address: the account whose
// signature Settle and Close require, so a settler can confirm its own
// operator key is this channel's recipient before it submits anything. It
// is a read, so it simulates the contract's to getter rather than
// submitting a transaction, and needs no signer. No one-way-channel
// instance's responses were ever recorded (see channel.go's doc comment),
// so it is served by the same constructed simulateTransaction stub
// TestChannel_Getters reads through, and no real network connection is
// opened. No // Output: is asserted, deliberately: go test then only
// compiles this example, which is enough to break the build if the
// signature changes, while TestChannel_Getters asserts the decoded address.
func ExampleChannel_To() {
	const (
		contractID        = "CB2IEP4SQ2GC5747HFHNMXEYWEULC5Z5TTTLET2QA4CAA5SYCWAXFKAW"
		networkPassphrase = "Test SDF Network ; September 2015"
		recipient         = "GCWV2YQTXWP72QTU5YX5FM237RCHY6REV6BL6TKBEFCQ5R2QCTX67VUG"
	)
	result, err := ScvAddress(recipient)
	if err != nil {
		fmt.Println("stub result:", err)
		return
	}
	resultXDR, err := MarshalScValBase64(result)
	if err != nil {
		fmt.Println("stub result:", err)
		return
	}
	srv := httptest.NewServer(simulateResultHandler(resultXDR))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	channel := NewChannel(NewClient(srv.URL, nil), contractID, networkPassphrase)
	to, err := channel.To(ctx)
	if err != nil {
		fmt.Println("to:", err)
		return
	}
	fmt.Println("channel recipient:", to)
}

// ExampleChannel_Token reads the address of the SEP-41 token the channel
// holds. Deposited, Balance, Withdrawn, and every commitment amount are
// integers in that token's smallest unit, so a caller needs it to know
// what those numbers are denominated in, and to total exposure per token
// rather than across tokens. It is a read, so it simulates the contract's
// token getter rather than submitting a transaction, and needs no signer.
// No one-way-channel instance's responses were ever recorded (see
// channel.go's doc comment), so it is served by the same constructed
// simulateTransaction stub TestChannel_Getters reads through, and no real
// network connection is opened. No // Output: is asserted, deliberately:
// go test then only compiles this example, which is enough to break the
// build if the signature changes, while TestChannel_Getters asserts the
// decoded address.
func ExampleChannel_Token() {
	const (
		contractID        = "CB2IEP4SQ2GC5747HFHNMXEYWEULC5Z5TTTLET2QA4CAA5SYCWAXFKAW"
		networkPassphrase = "Test SDF Network ; September 2015"
		tokenID           = "CDLZFC3SYJYDZT7K67VZ75HPJVIEUVNIXF47ZG2FB2RMQQVU2HHGCYSC"
	)
	result, err := ScvAddress(tokenID)
	if err != nil {
		fmt.Println("stub result:", err)
		return
	}
	resultXDR, err := MarshalScValBase64(result)
	if err != nil {
		fmt.Println("stub result:", err)
		return
	}
	srv := httptest.NewServer(simulateResultHandler(resultXDR))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	channel := NewChannel(NewClient(srv.URL, nil), contractID, networkPassphrase)
	token, err := channel.Token(ctx)
	if err != nil {
		fmt.Println("token:", err)
		return
	}
	fmt.Println("channel token:", token)
}

// ExampleChannel_TopUp deposits more into an open channel, authorized by
// the funder as the transaction's source account. Unlike the cumulative
// amount Settle and Close take, TopUp's amount is additional: it is added
// to what the channel already holds. The returned hash identifies the
// submitted transaction, and is returned alongside an error too once the
// node has answered sendTransaction, so the caller can record it either
// way.
//
// No one-way-channel top_up was ever recorded (see channel.go's doc
// comment), so this replays the one recorded single-party write flow this
// package has, price_book's publish
// (testdata/stellar/pricebook_publish_*.json), signed by the disposable
// testnet key that flow was captured from. TopUp goes through the same
// InvokeAndSubmit sequence (account lookup, simulate, submit, poll), so no
// real network connection is opened, but the hash it would print is that
// recorded publish transaction's, not a top_up's. No // Output: is
// asserted, deliberately: go test then only compiles this example, which
// is enough to break the build if the signature changes.
func ExampleChannel_TopUp() {
	const (
		contractID        = "CB2IEP4SQ2GC5747HFHNMXEYWEULC5Z5TTTLET2QA4CAA5SYCWAXFKAW"
		networkPassphrase = "Test SDF Network ; September 2015"
	)
	handler, err := sequencedFixtureHandler(map[string][]string{
		"getLedgerEntries":    {"pricebook_publish_01_getledgerentries_account"},
		"simulateTransaction": {"pricebook_publish_02_simulate"},
		"sendTransaction":     {"pricebook_publish_03_send"},
		"getTransaction":      {"pricebook_publish_04_gettransaction_success"},
	})
	if err != nil {
		fmt.Println("fixtures:", err)
		return
	}
	srv := httptest.NewServer(handler)
	defer srv.Close()

	// The disposable testnet key the replayed flow was captured from,
	// acting here as the channel's funder.
	funder, err := keypair.ParseFull("SBE7WEPVPEWTUGU2BV5UKXMATWS5P47HZQQ3VPCVCHMXK37UMS63DUFU")
	if err != nil {
		fmt.Println("funder key:", err)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	channel := NewChannel(NewClient(srv.URL, nil), contractID, networkPassphrase)
	hash, err := channel.TopUp(ctx, funder, big.NewInt(5_000))
	if err != nil {
		fmt.Println("top_up:", err, "transaction:", hash)
		return
	}
	fmt.Println("top_up submitted:", hash)
}

// ExampleChannel_Withdrawn reads the total the recipient has withdrawn so
// far. It is cumulative, the same unit commitments are, so a commitment
// for an amount at or below it has already been paid out in full: that is
// how settle.Submitter.ReconcileSubmitting decides, after a restart,
// whether a settle that was in flight when the process stopped actually
// landed. It is a read, so it simulates the contract's withdrawn getter
// rather than submitting a transaction, and needs no signer. No
// one-way-channel instance's responses were ever recorded (see
// channel.go's doc comment), so it is served by the same constructed
// simulateTransaction stub TestChannel_Getters reads through, and no real
// network connection is opened. No // Output: is asserted, deliberately:
// go test then only compiles this example, which is enough to break the
// build if the signature changes, while TestChannel_Getters asserts the
// decoded amount.
func ExampleChannel_Withdrawn() {
	const (
		contractID        = "CB2IEP4SQ2GC5747HFHNMXEYWEULC5Z5TTTLET2QA4CAA5SYCWAXFKAW"
		networkPassphrase = "Test SDF Network ; September 2015"
	)
	result, err := ScvI128(big.NewInt(300))
	if err != nil {
		fmt.Println("stub result:", err)
		return
	}
	resultXDR, err := MarshalScValBase64(result)
	if err != nil {
		fmt.Println("stub result:", err)
		return
	}
	srv := httptest.NewServer(simulateResultHandler(resultXDR))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	channel := NewChannel(NewClient(srv.URL, nil), contractID, networkPassphrase)
	withdrawn, err := channel.Withdrawn(ctx)
	if err != nil {
		fmt.Println("withdrawn:", err)
		return
	}
	fmt.Println("total withdrawn:", withdrawn)
}

// TestReadI128Errors covers readI128's decode branch: the simulation
// succeeds but returns a value that is not an i128.
func TestReadI128Errors(t *testing.T) {
	notI128, err := MarshalScValBase64(ScvU32(7))
	if err != nil {
		t.Fatalf("marshal u32: %v", err)
	}
	srv := simulateResultServer(t, notI128)
	c := NewChannel(NewClient(srv.URL, nil), "CB2IEP4SQ2GC5747HFHNMXEYWEULC5Z5TTTLET2QA4CAA5SYCWAXFKAW", "")

	_, err = c.readI128(context.Background(), "balance")
	if err == nil {
		t.Fatal("readI128 accepted a u32 result, want a decode error")
	}
	if !strings.Contains(err.Error(), "channel: balance: decode result") {
		t.Errorf("error = %q, want it to name the function and the decode step", err)
	}
}

func TestChannel_ReadI128_Errors(t *testing.T) {
	// We test readI128 errors via the getters that invoke it (Deposited, Balance, Withdrawn).
	tests := []struct {
		name     string
		function func(*Channel) (any, error)
		respXDR  func() (string, error)
		wantErr  string
	}{
		{
			name:     "WrongType",
			function: func(c *Channel) (any, error) { return c.Deposited(context.Background()) },
			respXDR:  func() (string, error) { return MarshalScValBase64(ScvU32(42)) },
			wantErr:  "channel: deposited: decode result: stellar: expected ScVal type ScValTypeScvI128",
		},
		{
			name:     "WrongTypeOnBalance",
			function: func(c *Channel) (any, error) { return c.Balance(context.Background()) },
			respXDR:  func() (string, error) { return MarshalScValBase64(ScvU32(1)) },
			wantErr:  "channel: balance: decode result: stellar: expected ScVal type ScValTypeScvI128",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			xdrVal, err := tt.respXDR()
			if err != nil {
				t.Fatalf("build response xdr: %v", err)
			}
			srv := simulateResultServer(t, xdrVal)
			channel := NewChannel(NewClient(srv.URL, nil), "CB2IEP4SQ2GC5747HFHNMXEYWEULC5Z5TTTLET2QA4CAA5SYCWAXFKAW", "")

			_, err = tt.function(channel)
			if err == nil {
				t.Fatalf("%s expected error containing %q, got nil", tt.name, tt.wantErr)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("%s error = %q, want error containing %q", tt.name, err, tt.wantErr)
			}
		})
	}
}

// TestReadI128Coverage covers readI128's simulation branch: the RPC call
// itself fails, and the error names the getter that failed.
func TestReadI128Coverage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "rpc down", http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)
	c := NewChannel(NewClient(srv.URL, nil), "CB2IEP4SQ2GC5747HFHNMXEYWEULC5Z5TTTLET2QA4CAA5SYCWAXFKAW", "")

	_, err := c.readI128(context.Background(), "deposited")
	if err == nil {
		t.Fatal("readI128 returned no error when the RPC call failed")
	}
	if !strings.Contains(err.Error(), "channel: deposited:") {
		t.Errorf("error = %q, want it to name the deposited getter", err)
	}
}

// The remaining tests in this file exercise Channel's RPC-calling paths
// against constructed-but-schema-accurate responses, not a genuine chain
// capture. That's not because the contract is broken — see channel.go's
// doc comment: it deploys and works fine once you know to give
// commitment_key as hex — it's simply that no live-deployed instance's
// fixtures were captured for this test file specifically. What's
// actually being tested here is this package's own request-building and
// response-decoding — the RPC round trip itself (SimulateCall,
// InvokeAndSubmit) is the same code already exercised live by
// pricebook_test.go and registry_test.go.

func TestChannel_RefundWaitingPeriod_Errors(t *testing.T) {
	tests := []struct {
		name    string
		server  *httptest.Server
		wantErr string
	}{
		{
			name: "simulation failure",
			server: httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"error":{"code":-32603,"message":"Simulation failed"}}`))
			})),
			wantErr: "channel: refund_waiting_period",
		},
		{
			name: "decode failure",
			// A well-formed ScVal of the wrong type (bool false) reaches
			// DecodeU32 and fails there.
			server:  simulateResultServer(t, "AAAAAAAAAAA="),
			wantErr: "channel: refund_waiting_period: decode result",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			defer tt.server.Close()
			c := NewChannel(NewClient(tt.server.URL, nil), "CB2IEP4SQ2GC5747HFHNMXEYWEULC5Z5TTTLET2QA4CAA5SYCWAXFKAW", "")
			_, err := c.RefundWaitingPeriod(context.Background())
			if err == nil {
				t.Fatal("RefundWaitingPeriod returned nil error, want error")
			}
			if got := err.Error(); len(got) == 0 || !contains(got, tt.wantErr) {
				t.Errorf("RefundWaitingPeriod error = %v, want substring %q", err, tt.wantErr)
			}
		})
	}
}

func contains(s, substr string) bool {
	return len(s) >= len(substr) && (s == substr || len(substr) == 0 || searchString(s, substr))
}

func searchString(s, substr string) bool {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}
