package stellar

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stellar/go-stellar-sdk/keypair"
	"github.com/stellar/go-stellar-sdk/strkey"
	"github.com/stellar/go-stellar-sdk/xdr"
)

// realOperator is a real operator address with real published price book
// versions on the deployed testnet price_book contract (§4:
// CB2IEP4SQ2GC5747HFHNMXEYWEULC5Z5TTTLET2QA4CAA5SYCWAXFKAW), discovered via
// a live getEvents call against that contract. Used only as a fixed value
// the recorded fixtures below were captured against — these tests never
// touch the network themselves.
const realOperator = "GDOLCHAOYP63BEHGAUJJS5IVQNUXLPBWCHO2HZRBTZRU52XBMW2TRJLM"

// unpublishedOperator has never published a price book on the contract
// above — used to capture the real NotFound error shape.
const unpublishedOperator = "GBRPYHIL2CI3FNQ4BXLFMNDLFJUNPU2HY3ZMFSHONUCEOASW7QC7OX2H"

const realPriceBookContractID = "CB2IEP4SQ2GC5747HFHNMXEYWEULC5Z5TTTLET2QA4CAA5SYCWAXFKAW"

// readFixtureRaw loads a recorded RPC response by fixture name. It takes
// no *testing.T — unlike loadFixtureRaw — so a doc Example, which cannot
// receive one, can replay the same recorded responses this file's tests do.
func readFixtureRaw(name string) ([]byte, error) {
	path := filepath.Join("..", "..", "testdata", "stellar", name+".json")
	return os.ReadFile(path)
}

func loadFixtureRaw(t *testing.T, name string) []byte {
	t.Helper()
	data, err := readFixtureRaw(name)
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	return data
}

// singleFixtureServer replays one recorded response for every request —
// enough for any PriceBook read, which issues exactly one simulateTransaction
// call.
func singleFixtureServer(t *testing.T, name string) *httptest.Server {
	t.Helper()
	data := loadFixtureRaw(t, name)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(data)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// methodRoutedServer dispatches each request to the fixture named by
// byMethod[<rpc method>], for replaying a multi-call flow (the write path:
// getLedgerEntries, simulateTransaction, sendTransaction, getTransaction)
// deterministically. getTransaction is called repeatedly while polling;
// the same fixture (the final, settled one) is returned every time, which
// is fine since these tests only exercise the "already settled" case.
func methodRoutedServer(t *testing.T, byMethod map[string]string) *httptest.Server {
	t.Helper()
	fixtures := make(map[string][]byte, len(byMethod))
	for method, name := range byMethod {
		fixtures[method] = loadFixtureRaw(t, name)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method string `json:"method"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		data, ok := fixtures[req.Method]
		if !ok {
			http.Error(w, "no fixture routed for method "+req.Method, http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(data)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestPriceBook_Latest(t *testing.T) {
	srv := singleFixtureServer(t, "pricebook_latest")
	pb := NewPriceBook(NewClient(srv.URL, nil), realPriceBookContractID, "")

	got, err := pb.Latest(context.Background(), realOperator)
	if err != nil {
		t.Fatalf("Latest returned unexpected error: %v", err)
	}
	if got != 11 {
		t.Errorf("Latest = %d, want 11 (the real on-chain value at capture time)", got)
	}
}

func TestPriceBook_Latest_NotFound(t *testing.T) {
	srv := singleFixtureServer(t, "pricebook_latest_not_found")
	pb := NewPriceBook(NewClient(srv.URL, nil), realPriceBookContractID, "")

	_, err := pb.Latest(context.Background(), unpublishedOperator)
	if err == nil {
		t.Fatal("Latest returned nil error for an operator with no published price book")
	}
	var simErr *ErrSimulationFailed
	if !errors.As(err, &simErr) {
		t.Fatalf("error %v does not wrap *ErrSimulationFailed", err)
	}
	// The real contract's NotFound is error discriminant 2 (§4); the
	// simulation's diagnostic text carries it as "Error(Contract, #2)".
	if !strings.Contains(simErr.Message, "#2") {
		t.Errorf("error message %q does not mention the NotFound discriminant", simErr.Message)
	}
}

func TestPriceBook_VersionAt(t *testing.T) {
	srv := singleFixtureServer(t, "pricebook_version_at")
	pb := NewPriceBook(NewClient(srv.URL, nil), realPriceBookContractID, "")

	got, err := pb.VersionAt(context.Background(), realOperator, 4600000)
	if err != nil {
		t.Fatalf("VersionAt returned unexpected error: %v", err)
	}
	if got != 2 {
		t.Errorf("VersionAt = %d, want 2", got)
	}
}

func TestPriceBook_GetVersion(t *testing.T) {
	srv := singleFixtureServer(t, "pricebook_get_version")
	pb := NewPriceBook(NewClient(srv.URL, nil), realPriceBookContractID, "")

	got, err := pb.GetVersion(context.Background(), realOperator, 2)
	if err != nil {
		t.Fatalf("GetVersion returned unexpected error: %v", err)
	}
	if got.Operator != realOperator {
		t.Errorf("Operator = %q, want %q", got.Operator, realOperator)
	}
	if got.Version != 2 {
		t.Errorf("Version = %d, want 2", got.Version)
	}
	if got.URI != "https://example.com/tallybook-testnet-schedule-v2.json" {
		t.Errorf("URI = %q", got.URI)
	}
	if got.EffectiveLedger != 4600000 {
		t.Errorf("EffectiveLedger = %d, want 4600000", got.EffectiveLedger)
	}
	wantHash := "e759c25665bbca00d8f9efc4cfeb5a642613205085fca0bf75f805fdfc7525b7"
	if hex.EncodeToString(got.ScheduleHash[:]) != wantHash {
		t.Errorf("ScheduleHash = %s, want %s", hex.EncodeToString(got.ScheduleHash[:]), wantHash)
	}
}

// TestPriceBook_Publish replays a genuine successful publish flow captured
// live against the testnet contract (a disposable, friendbot-funded test
// account — see testdata/stellar/README.md), covering the full write path:
// fetching the signer's sequence number, simulating to obtain the resource
// footprint and recorded authorization, signing, submitting, and polling
// to a SUCCESS result whose real on-chain return value (not simulation's
// predicted one) is decoded and returned.
func TestPriceBook_Publish(t *testing.T) {
	srv := methodRoutedServer(t, map[string]string{
		"getLedgerEntries":    "pricebook_publish_01_getledgerentries_account",
		"simulateTransaction": "pricebook_publish_02_simulate",
		"sendTransaction":     "pricebook_publish_03_send",
		"getTransaction":      "pricebook_publish_04_gettransaction_success",
	})
	pb := NewPriceBook(NewClient(srv.URL, nil), realPriceBookContractID, "Test SDF Network ; September 2015")

	// The disposable signer whose real, successful publish this fixture
	// set was captured from. Its seed is testnet-only throwaway material
	// with no funds worth protecting; the contract call it authorizes here
	// against a mock server is exactly the one captured live.
	signer, err := keypair.ParseFull("SBE7WEPVPEWTUGU2BV5UKXMATWS5P47HZQQ3VPCVCHMXK37UMS63DUFU")
	if err != nil {
		t.Fatalf("parse signer: %v", err)
	}

	var scheduleHash [32]byte
	copy(scheduleHash[:], []byte("test-schedule-v-probe-capture--")) // placeholder; exact bytes don't matter, the mock server ignores args

	version, hash, err := pb.Publish(context.Background(), signer, scheduleHash, "https://example.com/schedule.json", 4600000)
	if err != nil {
		t.Fatalf("Publish returned unexpected error: %v", err)
	}
	if version != 2 {
		t.Errorf("version = %d, want 2 (the real on-chain return value — this signer had already published version 1 in an earlier live capture)", version)
	}
	if hash != "9bf5edffad2c4dc70fa82e26b042dfc8b7d704a0054749154bfac064192fe68c" {
		t.Errorf("hash = %q", hash)
	}
}

// ExampleNewPriceBook shows one accepted and one rejected contract ID.
// NewPriceBook itself never fails — its doc comment promises only a
// binding, and contractID is stored verbatim — so a malformed ID surfaces
// its error on the first call that has to decode it, here Latest, before
// any RPC request is built. The chain back to the caller wraps with %w
// throughout, so errors.Is identifies the sentinel rather than any message
// text.
func ExampleNewPriceBook() {
	// Never contacted: both paths below finish before a request is built.
	client := NewClient("https://soroban-testnet.stellar.org", nil)

	// Accepted: the deployed testnet price_book contract's own C... strkey,
	// stored verbatim alongside the network passphrase.
	pb := NewPriceBook(client, realPriceBookContractID, "Test SDF Network ; September 2015")
	fmt.Println(pb.ContractID)
	fmt.Println(pb.NetworkPassphrase)

	// Rejected: the same strkey with a corrupted version byte — first
	// character changed C -> D, decoding to version byte 24 where the
	// contract's is 16, and strkey defines no version byte 24. Construction
	// still succeeds silently; the first call that needs the contract
	// address fails with strkey's sentinel.
	bad := NewPriceBook(client, "D"+realPriceBookContractID[1:], "")
	_, err := bad.Latest(context.Background(), realOperator)
	fmt.Println(errors.Is(err, strkey.ErrInvalidVersionByte))

	// Output:
	// CB2IEP4SQ2GC5747HFHNMXEYWEULC5Z5TTTLET2QA4CAA5SYCWAXFKAW
	// Test SDF Network ; September 2015
	// true
}

// ExamplePriceBook_Latest shows how to read an operator's current price book
// version. It replays the recorded testnet latest response through a local
// fixture server, so it opens no real network or database connection. The
// example intentionally has no // Output: assertion because go test should
// only compile this example and must not require a live Soroban endpoint.
func ExamplePriceBook_Latest() {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	handler, err := sequencedFixtureHandler(map[string][]string{
		"simulateTransaction": {"pricebook_latest"},
	})
	if err != nil {
		log.Fatal(err)
	}
	srv := httptest.NewServer(handler)
	defer srv.Close()

	pb := NewPriceBook(NewClient(srv.URL, nil), realPriceBookContractID, "")
	_, _ = pb.Latest(ctx, realOperator)
}

func ExamplePriceBook() {
	// Construct a PriceBook binding via NewPriceBook — all three fields
	// are provided by the caller; the package stores them verbatim.
	client := NewClient("https://soroban-testnet.stellar.org", nil)
	pb := NewPriceBook(client, realPriceBookContractID, "Test SDF Network ; September 2015")

	fmt.Println("ContractID:", pb.ContractID)
	fmt.Println("NetworkPassphrase:", pb.NetworkPassphrase)
	fmt.Println("Client is nil:", pb.Client == nil)

	// Demonstrate usage: Latest only needs the operator argument; the
	// binding stores the rest.
	_, err := pb.Latest(context.Background(), realOperator)
	if err != nil {
		fmt.Println("Latest error (expected on first capture):", err)
	}

	// Output:
	// ContractID: CB2IEP4SQ2GC5747HFHNMXEYWEULC5Z5TTTLET2QA4CAA5SYCWAXFKAW
	// NetworkPassphrase: Test SDF Network ; September 2015
	// Client is nil: false
}

func ExamplePriceBookVersion() {
	// PriceBookVersion mirrors the on-chain struct returned by
	// PriceBook.GetVersion. All fields are decoded from the contract's XDR
	// response — the package fills every field; callers read them.
	//
	// Operator, Version, URI, EffectiveLedger, and ScheduleHash come from
	// the publish call; PublishedLedger is the ledger at which the version
	// was recorded (set by the contract, not the publisher).
	v := PriceBookVersion{
		Operator:        "GDOLCHAOYP63BEHGAUJJS5IVQNUXLPBWCHO2HZRBTZRU52XBMW2TRJLM",
		Version:         1,
		ScheduleHash:    [32]byte{0xab, 0xcd}, // first two bytes non-zero; rest zero-padded
		URI:             "https://pay.example.com/schedule-v1.json",
		EffectiveLedger: 5_000_000,
		PublishedLedger: 4_999_900,
	}
	fmt.Println("version:", v.Version)
	fmt.Println("uri:", v.URI)
	fmt.Println("effective_ledger:", v.EffectiveLedger)
	// Output:
	// version: 1
	// uri: https://pay.example.com/schedule-v1.json
	// effective_ledger: 5000000
}

// ExamplePriceBook_VersionAt looks up which price book version applied at a
// ledger, the question to ask before pricing or anchoring usage observed
// there. It replays the recorded version_at fixture. No // Output: is
// asserted, deliberately: go test then only compiles this example, which is
// enough to break the build if the signature changes, while
// TestPriceBook_VersionAt asserts the value.
func ExamplePriceBook_VersionAt() {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	handler, err := sequencedFixtureHandler(map[string][]string{
		"simulateTransaction": {"pricebook_version_at"},
	})
	if err != nil {
		log.Fatal(err)
	}
	srv := httptest.NewServer(handler)
	defer srv.Close()

	pb := NewPriceBook(NewClient(srv.URL, nil), realPriceBookContractID, "Test SDF Network ; September 2015")
	version, err := pb.VersionAt(ctx, realOperator, 4600000)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("version in effect:", version)
}

// ExamplePriceBook_Publish publishes a price schedule. The signer is both the
// transaction source and the operator, so no separate operator argument is
// passed. It replays the recorded responses of a real testnet publish through
// a local server, so it opens no network connection; the asserted output is
// the version and transaction hash recorded in those responses.
func ExamplePriceBook_Publish() {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	handler, err := sequencedFixtureHandler(map[string][]string{
		"getLedgerEntries":    {"pricebook_publish_01_getledgerentries_account"},
		"simulateTransaction": {"pricebook_publish_02_simulate"},
		"sendTransaction":     {"pricebook_publish_03_send"},
		"getTransaction":      {"pricebook_publish_04_gettransaction_success"},
	})
	if err != nil {
		log.Fatal(err)
	}
	srv := httptest.NewServer(handler)
	defer srv.Close()

	signer, err := keypair.ParseFull("SBE7WEPVPEWTUGU2BV5UKXMATWS5P47HZQQ3VPCVCHMXK37UMS63DUFU")
	if err != nil {
		log.Fatal(err)
	}
	pb := NewPriceBook(NewClient(srv.URL, nil), realPriceBookContractID, "Test SDF Network ; September 2015")
	scheduleHash := sha256.Sum256([]byte("example price schedule"))
	version, tx, err := pb.Publish(ctx, signer, scheduleHash, "https://example.com/schedule.json", 4750000)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("published version:", version)
	fmt.Println("transaction:", tx)
	// Output:
	// published version: 2
	// transaction: 9bf5edffad2c4dc70fa82e26b042dfc8b7d704a0054749154bfac064192fe68c
}

// ExamplePriceBook_GetVersion reads the full published record for one of an
// operator's price book versions: the schedule hash a collector checks its
// local schedule against, the URI it was published at, and the ledger it
// takes effect from. It is a read, so it simulates get_version rather than
// submitting a transaction and needs no signer. It replays the recorded
// testdata/stellar/pricebook_get_version.json, so no real network
// connection is opened. No // Output: is asserted, deliberately: go test
// then only compiles this example, which is enough to break the build if
// the signature changes, while TestPriceBook_GetVersion asserts every
// decoded field.
func ExamplePriceBook_GetVersion() {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	handler, err := sequencedFixtureHandler(map[string][]string{
		"simulateTransaction": {"pricebook_get_version"},
	})
	if err != nil {
		log.Fatal(err)
	}
	srv := httptest.NewServer(handler)
	defer srv.Close()

	pb := NewPriceBook(NewClient(srv.URL, nil), realPriceBookContractID, "Test SDF Network ; September 2015")
	v, err := pb.GetVersion(ctx, realOperator, 2)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("version:", v.Version)
	fmt.Println("uri:", v.URI)
	fmt.Println("effective ledger:", v.EffectiveLedger)
	fmt.Printf("schedule hash: %x\n", v.ScheduleHash)
}

// TestPriceBook_Latest_InvalidOperator covers the ScvAddress error branch of
// Latest — when the operator argument is not a valid G... or C... strkey the
// function returns an error before making any RPC call.
func TestPriceBook_Latest_InvalidOperator(t *testing.T) {
	tests := []struct {
		name     string
		operator string
	}{
		{"empty", ""},
		{"not strkey", "not-a-valid-address"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// No server needed: ScvAddress fails before the first RPC call.
			pb := NewPriceBook(NewClient("http://127.0.0.1:0", nil), realPriceBookContractID, "")
			_, err := pb.Latest(context.Background(), tt.operator)
			if err == nil {
				t.Fatalf("Latest(%q) returned nil error, want error for invalid operator", tt.operator)
			}
			if !strings.Contains(err.Error(), "price_book: latest:") {
				t.Errorf("error %q does not carry expected price_book: latest: prefix", err.Error())
			}
		})
	}
}

// TestPriceBook_Latest_BadResult covers the DecodeU32 error branch of Latest —
// when the simulate call succeeds but returns an ScVal of the wrong type
// (ScvVoid here, recorded in testdata/stellar/pricebook_latest_bad_result.json).
func TestPriceBook_Latest_BadResult(t *testing.T) {
	srv := singleFixtureServer(t, "pricebook_latest_bad_result")
	pb := NewPriceBook(NewClient(srv.URL, nil), realPriceBookContractID, "")

	_, err := pb.Latest(context.Background(), realOperator)
	if err == nil {
		t.Fatal("Latest with wrong-type ScVal returned nil error, want DecodeU32 error")
	}
	if !strings.Contains(err.Error(), "price_book: latest:") {
		t.Errorf("error %q does not carry expected price_book: latest: prefix", err.Error())
	}
}

// TestPriceBook_GetVersion_ErrorPaths covers the three error branches of
// GetVersion: an invalid operator address (ScvAddress), a simulation failure
// (ErrSimulationFailed), and an un-decodable result (wrong map structure).
func TestPriceBook_GetVersion_ErrorPaths(t *testing.T) {
	tests := []struct {
		name        string
		operator    string
		fixtureBody string
		wantErrIs   func(error) bool
	}{
		{
			name:     "invalid operator address",
			operator: "not-a-stellar-address",
			// server never reached; ScvAddress rejects it first
			fixtureBody: `{"jsonrpc":"2.0","id":1,"result":{"latestLedger":1}}`,
			wantErrIs:   func(err error) bool { return err != nil },
		},
		{
			name:        "simulation failure",
			operator:    realOperator,
			fixtureBody: `{"jsonrpc":"2.0","id":1,"result":{"error":"HostError: Error(Contract, #2)","latestLedger":1}}`,
			wantErrIs: func(err error) bool {
				var simErr *ErrSimulationFailed
				return errors.As(err, &simErr)
			},
		},
		{
			name:     "result wrong type (u32 instead of map)",
			operator: realOperator,
			// returnVal is a u32 ScVal encoded as base64 — simulateTransaction
			// wraps it in a "results" array with a "xdr" field.
			fixtureBody: func() string {
				u32Xdr, _ := MarshalScValBase64(ScvU32(42))
				return `{"jsonrpc":"2.0","id":1,"result":{"results":[{"xdr":"` + u32Xdr + `"}],"latestLedger":1}}`
			}(),
			wantErrIs: func(err error) bool { return err != nil },
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			body := []byte(tc.fixtureBody)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write(body)
			}))
			t.Cleanup(srv.Close)

			pb := NewPriceBook(NewClient(srv.URL, nil), realPriceBookContractID, "")
			_, err := pb.GetVersion(context.Background(), tc.operator, 1)
			if !tc.wantErrIs(err) {
				t.Errorf("GetVersion error = %v, did not match expected condition", err)
			}
		})
	}
}

// simulateSuccessServer returns a server that always responds with a
// simulateTransaction success whose return value is the provided ScVal.
func simulateSuccessServer(t *testing.T, returnVal xdr.ScVal) *httptest.Server {
	t.Helper()
	xdrB64, err := MarshalScValBase64(returnVal)
	if err != nil {
		t.Fatalf("simulateSuccessServer: MarshalScValBase64: %v", err)
	}
	body, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"result": map[string]any{
			"transactionData": "AAAA",
			"minResourceFee":  "100",
			"events":          []any{},
			"results":         []map[string]any{{"xdr": xdrB64}},
		},
	})
	if err != nil {
		t.Fatalf("simulateSuccessServer: json.Marshal: %v", err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// buildGetTransactionSuccessBody returns a JSON getTransaction SUCCESS
// response whose resultMetaXdr encodes a TransactionMeta V3 carrying returnVal
// as its Soroban return value.
func buildGetTransactionSuccessBody(t *testing.T, returnVal xdr.ScVal) []byte {
	t.Helper()
	meta := xdr.TransactionMeta{
		V: 3,
		V3: &xdr.TransactionMetaV3{
			Ext:         xdr.ExtensionPoint{V: 0},
			SorobanMeta: &xdr.SorobanTransactionMeta{Ext: xdr.SorobanTransactionMetaExt{V: 0}, ReturnValue: returnVal},
		},
	}
	raw, err := meta.MarshalBinary()
	if err != nil {
		t.Fatalf("buildGetTransactionSuccessBody: MarshalBinary: %v", err)
	}
	body, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"result": map[string]any{
			"status":          "SUCCESS",
			"hash":            strings.Repeat("0", 64),
			"resultMetaXdr":   base64.StdEncoding.EncodeToString(raw),
			"ledger":          1000,
			"ledgerCloseTime": "1000",
			"resultXdr":       "",
		},
	})
	if err != nil {
		t.Fatalf("buildGetTransactionSuccessBody: json.Marshal: %v", err)
	}
	return body
}

// TestPriceBook_VersionAt_Errors covers the three error returns in VersionAt
// (Closes #501).
func TestPriceBook_VersionAt_Errors(t *testing.T) {
	t.Run("bad_operator_address", func(t *testing.T) {
		// ScvAddress returns an error for a non-strkey string.
		pb := NewPriceBook(NewClient("http://127.0.0.1:1", nil), realPriceBookContractID, "")
		_, err := pb.VersionAt(context.Background(), "not-a-valid-stellar-address", 1)
		if err == nil {
			t.Fatal("expected error for invalid operator address, got nil")
		}
		if !strings.Contains(err.Error(), "version_at") {
			t.Errorf("error %v does not mention version_at", err)
		}
	})

	t.Run("simulation_error", func(t *testing.T) {
		// simulate_transaction_error fixture returns result.error, triggering ErrSimulationFailed.
		srv := singleFixtureServer(t, "simulate_transaction_error")
		pb := NewPriceBook(NewClient(srv.URL, nil), realPriceBookContractID, "")
		_, err := pb.VersionAt(context.Background(), realOperator, 4600000)
		if err == nil {
			t.Fatal("expected error from simulation failure, got nil")
		}
		if !strings.Contains(err.Error(), "version_at") {
			t.Errorf("error %v does not mention version_at", err)
		}
	})

	t.Run("decode_result_wrong_type", func(t *testing.T) {
		// Server returns a successful simulation with an ScvString instead of ScvU32.
		srv := simulateSuccessServer(t, ScvString("not-uint32"))
		pb := NewPriceBook(NewClient(srv.URL, nil), realPriceBookContractID, "")
		_, err := pb.VersionAt(context.Background(), realOperator, 4600000)
		if err == nil {
			t.Fatal("expected decode error for wrong result type, got nil")
		}
		if !strings.Contains(err.Error(), "version_at") {
			t.Errorf("error %v does not mention version_at", err)
		}
	})
}

// TestPriceBook_Publish_Errors covers the reachable error returns in Publish.
// The ScvAddress(signer.Address()) branch is unreachable: keypair.Full always
// returns a valid G... strkey. The two reachable branches are InvokeAndSubmit
// failure and DecodeU32 failure on the return value (Closes #503).
func TestPriceBook_Publish_Errors(t *testing.T) {
	signer, err := keypair.ParseFull("SBE7WEPVPEWTUGU2BV5UKXMATWS5P47HZQQ3VPCVCHMXK37UMS63DUFU")
	if err != nil {
		t.Fatalf("parse signer: %v", err)
	}
	var scheduleHash [32]byte

	t.Run("invoke_and_submit_error", func(t *testing.T) {
		// getLedgerEntries succeeds; simulateTransaction returns an error response.
		srv := methodRoutedServer(t, map[string]string{
			"getLedgerEntries":    "pricebook_publish_01_getledgerentries_account",
			"simulateTransaction": "simulate_transaction_error",
		})
		pb := NewPriceBook(NewClient(srv.URL, nil), realPriceBookContractID, "Test SDF Network ; September 2015")
		_, _, err := pb.Publish(context.Background(), signer, scheduleHash, "https://example.com/schedule.json", 4750000)
		if err == nil {
			t.Fatal("expected error from InvokeAndSubmit failure, got nil")
		}
		if !strings.Contains(err.Error(), "publish") {
			t.Errorf("error %v does not mention publish", err)
		}
	})

	t.Run("decode_result_wrong_type", func(t *testing.T) {
		// Full 4-call flow succeeds but getTransaction returns an ScvString
		// as the Soroban return value instead of ScvU32.
		wrongTypeMeta := buildGetTransactionSuccessBody(t, ScvString("not-uint32"))
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var req struct {
				Method string `json:"method"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			fixtures := map[string]string{
				"getLedgerEntries":    "pricebook_publish_01_getledgerentries_account",
				"simulateTransaction": "pricebook_publish_02_simulate",
				"sendTransaction":     "pricebook_publish_03_send",
			}
			w.Header().Set("Content-Type", "application/json")
			if name, ok := fixtures[req.Method]; ok {
				data := loadFixtureRaw(t, name)
				_, _ = w.Write(data)
			} else {
				_, _ = w.Write(wrongTypeMeta)
			}
		}))
		t.Cleanup(srv.Close)
		pb := NewPriceBook(NewClient(srv.URL, nil), realPriceBookContractID, "Test SDF Network ; September 2015")
		_, _, err := pb.Publish(context.Background(), signer, scheduleHash, "https://example.com/schedule.json", 4750000)
		if err == nil {
			t.Fatal("expected decode error for non-U32 publish return value, got nil")
		}
		if !strings.Contains(err.Error(), "publish") {
			t.Errorf("error %v does not mention publish", err)
		}
	})
}

// TestDecodePriceBookVersionErrors covers the two shapes a price book
// version is never decoded from: a value that is not a map at all, and a
// map with none of the version's fields.
func TestDecodePriceBookVersionErrors(t *testing.T) {
	t.Run("not a map", func(t *testing.T) {
		if _, err := decodePriceBookVersion(ScvU32(1)); err == nil {
			t.Error("decodePriceBookVersion accepted a u32, want an error")
		}
	})

	t.Run("map with no fields", func(t *testing.T) {
		empty := &xdr.ScMap{}
		if _, err := decodePriceBookVersion(xdr.ScVal{Type: xdr.ScValTypeScvMap, Map: &empty}); err == nil {
			t.Error("decodePriceBookVersion accepted an empty map, want an error")
		}
	})
}

func TestDecodePriceBookVersion_Errors(t *testing.T) {
	validOperator, err := ScvAddress("GAAACAQDAQCQMBYIBEFAWDANBYHRAEISCMKBKFQXDAMRUGY4DUPB7JZX")
	if err != nil {
		t.Fatalf("setup address: %v", err)
	}

	buildValidMap := func() []xdr.ScMapEntry {
		return []xdr.ScMapEntry{
			{Key: ScvString("operator"), Val: validOperator},
			{Key: ScvString("version"), Val: ScvU32(1)},
			{Key: ScvString("schedule_hash"), Val: ScvBytes(make([]byte, 32))},
			{Key: ScvString("uri"), Val: ScvString("https://example.com/pricebook")},
			{Key: ScvString("effective_ledger"), Val: ScvU32(100)},
			{Key: ScvString("published_ledger"), Val: ScvU32(90)},
		}
	}

	tests := []struct {
		name    string
		entries []xdr.ScMapEntry
		mapVal  *xdr.ScVal
	}{
		{
			name: "not a map",
			mapVal: func() *xdr.ScVal {
				v := ScvU32(1)
				return &v
			}(),
		},
		{
			name: "missing operator",
			entries: func() []xdr.ScMapEntry {
				entries := buildValidMap()
				return entries[1:]
			}(),
		},
		{
			name: "invalid operator type",
			entries: func() []xdr.ScMapEntry {
				entries := buildValidMap()
				entries[0] = xdr.ScMapEntry{Key: ScvString("operator"), Val: ScvU32(999)}
				return entries
			}(),
		},
		{
			name: "missing version",
			entries: func() []xdr.ScMapEntry {
				entries := buildValidMap()
				return append(entries[:1], entries[2:]...)
			}(),
		},
		{
			name: "invalid version type",
			entries: func() []xdr.ScMapEntry {
				entries := buildValidMap()
				entries[1] = xdr.ScMapEntry{Key: ScvString("version"), Val: ScvString("not-u32")}
				return entries
			}(),
		},
		{
			name: "missing schedule_hash",
			entries: func() []xdr.ScMapEntry {
				entries := buildValidMap()
				return append(entries[:2], entries[3:]...)
			}(),
		},
		{
			name: "invalid schedule_hash bytes type",
			entries: func() []xdr.ScMapEntry {
				entries := buildValidMap()
				entries[2] = xdr.ScMapEntry{Key: ScvString("schedule_hash"), Val: ScvU32(123)}
				return entries
			}(),
		},
		{
			name: "schedule_hash wrong length",
			entries: func() []xdr.ScMapEntry {
				entries := buildValidMap()
				entries[2] = xdr.ScMapEntry{Key: ScvString("schedule_hash"), Val: ScvBytes([]byte{1, 2, 3})}
				return entries
			}(),
		},
		{
			name: "missing uri",
			entries: func() []xdr.ScMapEntry {
				entries := buildValidMap()
				return append(entries[:3], entries[4:]...)
			}(),
		},
		{
			name: "invalid uri type",
			entries: func() []xdr.ScMapEntry {
				entries := buildValidMap()
				entries[3] = xdr.ScMapEntry{Key: ScvString("uri"), Val: ScvU32(123)}
				return entries
			}(),
		},
		{
			name: "missing effective_ledger",
			entries: func() []xdr.ScMapEntry {
				entries := buildValidMap()
				return append(entries[:4], entries[5:]...)
			}(),
		},
		{
			name: "invalid effective_ledger type",
			entries: func() []xdr.ScMapEntry {
				entries := buildValidMap()
				entries[4] = xdr.ScMapEntry{Key: ScvString("effective_ledger"), Val: ScvString("abc")}
				return entries
			}(),
		},
		{
			name: "missing published_ledger",
			entries: func() []xdr.ScMapEntry {
				entries := buildValidMap()
				return entries[:5]
			}(),
		},
		{
			name: "invalid published_ledger type",
			entries: func() []xdr.ScMapEntry {
				entries := buildValidMap()
				entries[5] = xdr.ScMapEntry{Key: ScvString("published_ledger"), Val: ScvString("abc")}
				return entries
			}(),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var val xdr.ScVal
			if tt.mapVal != nil {
				val = *tt.mapVal
			} else {
				mapType := xdr.ScMap(tt.entries)
				mapPtr := &mapType
				val = xdr.ScVal{
					Type: xdr.ScValTypeScvMap,
					Map:  &mapPtr,
				}
			}

			_, err := decodePriceBookVersion(val)
			if err == nil {
				t.Errorf("decodePriceBookVersion() expected error for %s, got nil", tt.name)
			}
		})
	}
}

// TestDecodePriceBookVersionCoverage covers a map ScVal whose map pointer
// is nil, which the XDR union allows and the decoder must refuse.
func TestDecodePriceBookVersionCoverage(t *testing.T) {
	if _, err := decodePriceBookVersion(xdr.ScVal{Type: xdr.ScValTypeScvMap}); err == nil {
		t.Error("decodePriceBookVersion accepted a map ScVal with no map, want an error")
	}
}
