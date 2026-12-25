package stellar

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stellar/go-stellar-sdk/keypair"
	"github.com/stellar/go-stellar-sdk/network"
	"github.com/stellar/go-stellar-sdk/xdr"
)

// TestAuthorizeInvocation_MalformedContractID asserts that a malformed contract
// ID results in an error rather than a panic, satisfying CLAUDE.md §8 ("No
// panics outside main startup validation. A library function returns an error").
func TestAuthorizeInvocation_MalformedContractID(t *testing.T) {
	kp, err := keypair.Random()
	if err != nil {
		t.Fatalf("keypair.Random: %v", err)
	}

	tests := []struct {
		name       string
		contractID string
	}{
		{"empty string", ""},
		{"not base32", "NOTACONTRACTID!!!"},
		{"bad checksum", "CAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAB"},
		{"too short", "CAAA"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := AuthorizeInvocation("Test SDF Network ; September 2015", kp, tt.contractID, "fn", []xdr.ScVal{}, 100)
			if err == nil {
				t.Fatalf("AuthorizeInvocation(%q) returned nil error, want error for malformed contract ID", tt.contractID)
			}
			if !strings.Contains(err.Error(), "stellar:") {
				t.Errorf("error %q does not carry expected stellar: prefix", err.Error())
			}
		})
	}
}

// sameScVal compares two ScVals by their XDR encoding. ScVal holds pointers
// per union arm, so `==` compares pointer identity and a round-tripped value
// never matches the one it was built from.
func sameScVal(t *testing.T, a, b xdr.ScVal) bool {
	t.Helper()
	aRaw, err := a.MarshalBinary()
	if err != nil {
		t.Fatalf("marshal left ScVal: %v", err)
	}
	bRaw, err := b.MarshalBinary()
	if err != nil {
		t.Fatalf("marshal right ScVal: %v", err)
	}
	return bytes.Equal(aRaw, bRaw)
}

// metaB64 marshals a TransactionMeta to the base64 form decodeReturnValue
// takes, so each case states the meta it is testing rather than a blob.
func metaB64(t *testing.T, meta xdr.TransactionMeta) string {
	t.Helper()
	raw, err := meta.MarshalBinary()
	if err != nil {
		t.Fatalf("marshal meta: %v", err)
	}
	return base64.StdEncoding.EncodeToString(raw)
}

// TestDecodeReturnValue covers every branch of decodeReturnValue (#470): the
// two meta versions that carry a Soroban return value, and each way the meta
// can fail to carry one.
//
// The function's doc comment explains why both V3 and V4 are handled — the
// field moved across a protocol upgrade and either can be live depending on
// the network's protocol version — so both are asserted to return the value,
// not merely to avoid an error.
func TestDecodeReturnValue(t *testing.T) {
	want := ScvU32(42)
	v4Value := want

	tests := []struct {
		name    string
		meta    string
		want    *xdr.ScVal
		wantErr string
	}{
		{
			name: "v3 soroban meta carries the return value",
			meta: metaB64(t, xdr.TransactionMeta{
				V: 3,
				V3: &xdr.TransactionMetaV3{
					SorobanMeta: &xdr.SorobanTransactionMeta{ReturnValue: want},
				},
			}),
			want: &want,
		},
		{
			name: "v4 soroban meta carries the return value",
			meta: metaB64(t, xdr.TransactionMeta{
				V: 4,
				V4: &xdr.TransactionMetaV4{
					SorobanMeta: &xdr.SorobanTransactionMetaV2{ReturnValue: &v4Value},
				},
			}),
			want: &v4Value,
		},
		{
			name:    "not base64",
			meta:    "not base64!!",
			wantErr: "decode result meta",
		},
		{
			name:    "valid base64 that is not transaction meta",
			meta:    base64.StdEncoding.EncodeToString([]byte{0xff, 0xff, 0xff, 0xff}),
			wantErr: "unmarshal result meta",
		},
		{
			// V3 present but no Soroban meta: a classic (non-Soroban)
			// transaction, which has no return value to extract.
			name:    "v3 without soroban meta",
			meta:    metaB64(t, xdr.TransactionMeta{V: 3, V3: &xdr.TransactionMetaV3{}}),
			wantErr: "carries no Soroban return value",
		},
		{
			name:    "v4 without soroban meta",
			meta:    metaB64(t, xdr.TransactionMeta{V: 4, V4: &xdr.TransactionMetaV4{}}),
			wantErr: "carries no Soroban return value",
		},
		{
			// V4 Soroban meta whose ReturnValue pointer is nil — distinct
			// from "no Soroban meta", and the reason the V4 arm tests the
			// pointer rather than only the meta.
			name: "v4 soroban meta with a nil return value",
			meta: metaB64(t, xdr.TransactionMeta{
				V:  4,
				V4: &xdr.TransactionMetaV4{SorobanMeta: &xdr.SorobanTransactionMetaV2{}},
			}),
			wantErr: "carries no Soroban return value",
		},
		{
			// An older meta version the switch has no arm for at all.
			name:    "v2 meta",
			meta:    metaB64(t, xdr.TransactionMeta{V: 2, V2: &xdr.TransactionMetaV2{}}),
			wantErr: "carries no Soroban return value",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := decodeReturnValue(tt.meta)
			if tt.wantErr != "" {
				if err == nil {
					t.Fatalf("decodeReturnValue(%q) = %v, want error %q", tt.name, got, tt.wantErr)
				}
				if !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error = %q, want it to contain %q", err, tt.wantErr)
				}
				// Every error the function returns is prefixed, so a caller
				// can tell a decode failure from an RPC one.
				if !strings.HasPrefix(err.Error(), "stellar: ") {
					t.Errorf("error = %q, want the stellar: prefix", err)
				}
				if got != (xdr.ScVal{}) {
					t.Errorf("value = %v on error, want the zero ScVal", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("decodeReturnValue: %v", err)
			}
			// Compared by encoding, not by struct equality: ScVal holds
			// pointers, so a value that survived a marshal round trip is
			// never `==` to the one that went in.
			if !sameScVal(t, got, *tt.want) {
				t.Errorf("value = %v, want %v", got, *tt.want)
			}
		})
	}
}

// TestDecodeReturnValue_ReportsTheMetaVersion asserts the failure names the
// version it saw. Without it, "carries no Soroban return value" gives an
// operator nothing to act on; with it, they know which protocol shape arrived.
func TestDecodeReturnValue_ReportsTheMetaVersion(t *testing.T) {
	_, err := decodeReturnValue(metaB64(t, xdr.TransactionMeta{V: 2, V2: &xdr.TransactionMetaV2{}}))
	if err == nil {
		t.Fatal("decodeReturnValue(v2) = nil error, want one")
	}
	if !strings.Contains(err.Error(), "version 2") {
		t.Errorf("error = %q, want it to name version 2", err)
	}
}

// TestAuthCredentialsAddressKey covers every branch of
// authCredentialsAddressKey (#472).
//
// The function keys an auth entry by the address it authorizes, so
// mergeAuthEntries can tell a caller-supplied entry from the recorded one it
// supersedes. Its contract is "a comparable key, or false": every branch that
// cannot produce one must return false rather than an empty-but-true key,
// because an empty key would collide with every other entry that failed the
// same way.
func TestAuthCredentialsAddressKey(t *testing.T) {
	kp, err := keypair.Random()
	if err != nil {
		t.Fatalf("keypair.Random: %v", err)
	}
	accountAddr := xdr.MustAddress(kp.Address())
	scAddr := xdr.ScAddress{Type: xdr.ScAddressTypeScAddressTypeAccount, AccountId: &accountAddr}

	contractID := xdr.Hash{1, 2, 3}
	contractAddr := xdr.ScAddress{Type: xdr.ScAddressTypeScAddressTypeContract, ContractId: (*xdr.ContractId)(&contractID)}

	wantAccountKey, err := scAddr.MarshalBinary()
	if err != nil {
		t.Fatalf("marshal account address: %v", err)
	}
	wantContractKey, err := contractAddr.MarshalBinary()
	if err != nil {
		t.Fatalf("marshal contract address: %v", err)
	}

	tests := []struct {
		name    string
		creds   xdr.SorobanCredentials
		wantKey string
		wantOK  bool
	}{
		{
			name: "address credentials key by their account address",
			creds: xdr.SorobanCredentials{
				Type:    xdr.SorobanCredentialsTypeSorobanCredentialsAddress,
				Address: &xdr.SorobanAddressCredentials{Address: scAddr},
			},
			wantKey: string(wantAccountKey),
			wantOK:  true,
		},
		{
			name: "address credentials key by their contract address",
			creds: xdr.SorobanCredentials{
				Type:    xdr.SorobanCredentialsTypeSorobanCredentialsAddress,
				Address: &xdr.SorobanAddressCredentials{Address: contractAddr},
			},
			wantKey: string(wantContractKey),
			wantOK:  true,
		},
		{
			name: "addressV2 credentials key by their address",
			creds: xdr.SorobanCredentials{
				Type:      xdr.SorobanCredentialsTypeSorobanCredentialsAddressV2,
				AddressV2: &xdr.SorobanAddressCredentials{Address: scAddr},
			},
			wantKey: string(wantAccountKey),
			wantOK:  true,
		},
		{
			// The doc comment's stated exclusion: a source-account credential
			// has no address of its own to key by.
			name:   "source account has no address to key by",
			creds:  xdr.SorobanCredentials{Type: xdr.SorobanCredentialsTypeSorobanCredentialsSourceAccount},
			wantOK: false,
		},
		{
			// Type says Address but the union arm is nil — a malformed entry
			// from the network, which must not key as the empty string.
			name:   "address type with a nil address arm",
			creds:  xdr.SorobanCredentials{Type: xdr.SorobanCredentialsTypeSorobanCredentialsAddress},
			wantOK: false,
		},
		{
			name:   "addressV2 type with a nil addressV2 arm",
			creds:  xdr.SorobanCredentials{Type: xdr.SorobanCredentialsTypeSorobanCredentialsAddressV2},
			wantOK: false,
		},
		{
			name:   "an unknown credentials type",
			creds:  xdr.SorobanCredentials{Type: xdr.SorobanCredentialsType(99)},
			wantOK: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			key, ok := authCredentialsAddressKey(tt.creds)
			if ok != tt.wantOK {
				t.Fatalf("ok = %t, want %t", ok, tt.wantOK)
			}
			if !tt.wantOK {
				if key != "" {
					t.Errorf("key = %q, want empty when not ok", key)
				}
				return
			}
			if key != tt.wantKey {
				t.Errorf("key = %x, want %x", key, tt.wantKey)
			}
		})
	}
}

// TestAuthCredentialsAddressKey_DistinguishesAddresses is the property
// mergeAuthEntries actually depends on: two different addresses must not share
// a key, or a caller's entry would supersede an unrelated recorded one.
func TestAuthCredentialsAddressKey_DistinguishesAddresses(t *testing.T) {
	first, err := keypair.Random()
	if err != nil {
		t.Fatalf("keypair.Random: %v", err)
	}
	second, err := keypair.Random()
	if err != nil {
		t.Fatalf("keypair.Random: %v", err)
	}
	credsFor := func(address string) xdr.SorobanCredentials {
		t.Helper()
		accountID := xdr.MustAddress(address)
		return xdr.SorobanCredentials{
			Type: xdr.SorobanCredentialsTypeSorobanCredentialsAddress,
			Address: &xdr.SorobanAddressCredentials{Address: xdr.ScAddress{
				Type:      xdr.ScAddressTypeScAddressTypeAccount,
				AccountId: &accountID,
			}},
		}
	}

	firstKey, ok := authCredentialsAddressKey(credsFor(first.Address()))
	if !ok {
		t.Fatal("first address did not key")
	}
	secondKey, ok := authCredentialsAddressKey(credsFor(second.Address()))
	if !ok {
		t.Fatal("second address did not key")
	}
	if firstKey == secondKey {
		t.Error("two different addresses produced the same key")
	}

	// And an Address and an AddressV2 credential for the *same* address must
	// key identically, which is what lets a V2 entry supersede a V1 one.
	accountID := xdr.MustAddress(first.Address())
	v2Key, ok := authCredentialsAddressKey(xdr.SorobanCredentials{
		Type: xdr.SorobanCredentialsTypeSorobanCredentialsAddressV2,
		AddressV2: &xdr.SorobanAddressCredentials{Address: xdr.ScAddress{
			Type:      xdr.ScAddressTypeScAddressTypeAccount,
			AccountId: &accountID,
		}},
	})
	if !ok {
		t.Fatal("addressV2 did not key")
	}
	if v2Key != firstKey {
		t.Error("Address and AddressV2 for the same address produced different keys")
	}
}

// ExampleSimulateCall reads an operator's latest price book version through
// the generic call underneath the typed bindings. The source account is
// arbitrary because a simulated read never touches its state. It replays the
// recorded latest fixture. No // Output: is asserted, deliberately: go test
// then only compiles this example, which is enough to break the build if the
// signature changes, while TestPriceBook_Latest asserts the value this call
// returns.
func ExampleSimulateCall() {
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

	operator, err := ScvAddress(realOperator)
	if err != nil {
		log.Fatal(err)
	}
	result, err := SimulateCall(ctx, NewClient(srv.URL, nil), readOnlySourceAccount, realPriceBookContractID, "latest", []xdr.ScVal{operator})
	if err != nil {
		log.Fatal(err)
	}
	version, err := DecodeU32(result)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("latest version:", version)
}

// ExampleInvokeAndSubmit performs a single-party contract write: price_book's
// publish, where the signer is both the transaction source and the operator
// whose authorization the contract requires. A call that also needs a second
// party's authorization, such as resolve_dispute, uses
// InvokeAndSubmitWithAuth instead. The returned value is decoded from the
// settled transaction's own result metadata, not from what simulation
// predicted, so it is the value that actually landed on chain. It replays
// the recorded responses of a real testnet publish (account lookup,
// simulate, send, poll) through a local server, so no real network
// connection is opened; the asserted output is the version and transaction
// hash recorded in those responses.
func ExampleInvokeAndSubmit() {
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

	// The same disposable testnet signer TestPriceBook_Publish uses.
	signer, err := keypair.ParseFull("SBE7WEPVPEWTUGU2BV5UKXMATWS5P47HZQQ3VPCVCHMXK37UMS63DUFU")
	if err != nil {
		log.Fatal(err)
	}
	operator, err := ScvAddress(signer.Address())
	if err != nil {
		log.Fatal(err)
	}
	scheduleHash := sha256.Sum256([]byte("example price schedule"))
	args := []xdr.ScVal{
		operator,
		ScvBytes(scheduleHash[:]),
		ScvString("https://example.com/schedule.json"),
		ScvU32(4750000),
	}

	result, tx, err := InvokeAndSubmit(ctx, NewClient(srv.URL, nil), "Test SDF Network ; September 2015", signer, realPriceBookContractID, "publish", args)
	if err != nil {
		// tx is set on every failure after the node answered
		// sendTransaction (refused at submission, failed on chain, or a
		// return value that would not decode), so a caller can log the
		// hash it needs to investigate. It is empty only when nothing was
		// submitted.
		log.Fatal(err)
	}
	version, err := DecodeU32(result)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("published version:", version)
	fmt.Println("transaction:", tx)
	// Output:
	// published version: 2
	// transaction: 9bf5edffad2c4dc70fa82e26b042dfc8b7d704a0054749154bfac064192fe68c
}

// TestMuxedAccount covers the error branch of muxedAccount — when the
// supplied address string cannot be decoded as a G... account strkey.
func TestMuxedAccount(t *testing.T) {
	tests := []struct {
		name    string
		address string
		wantErr bool
	}{
		{"valid G address", "GDOLCHAOYP63BEHGAUJJS5IVQNUXLPBWCHO2HZRBTZRU52XBMW2TRJLM", false},
		{"empty string", "", true},
		{"not strkey", "not-a-valid-address!!", true},
		{"contract C address", "CB2IEP4SQ2GC5747HFHNMXEYWEULC5Z5TTTLET2QA4CAA5SYCWAXFKAW", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := muxedAccount(tt.address)
			if tt.wantErr && err == nil {
				t.Fatalf("muxedAccount(%q) returned nil error, want error", tt.address)
			}
			if !tt.wantErr && err != nil {
				t.Fatalf("muxedAccount(%q) returned unexpected error: %v", tt.address, err)
			}
		})
	}
}

// TestDecodeAuthEntries covers the two error branches of decodeAuthEntries:
// an entry that is not valid base64, and one that is valid base64 but whose
// bytes cannot be unmarshalled as an XDR SorobanAuthorizationEntry.
func TestDecodeAuthEntries(t *testing.T) {
	// Happy path: empty slice returns empty slice without error.
	t.Run("empty", func(t *testing.T) {
		got, err := decodeAuthEntries(nil)
		if err != nil {
			t.Fatalf("decodeAuthEntries(nil) = %v, want nil error", err)
		}
		if len(got) != 0 {
			t.Errorf("len(got) = %d, want 0", len(got))
		}
	})

	// Error path: entry is not valid base64.
	t.Run("invalid base64", func(t *testing.T) {
		_, err := decodeAuthEntries([]string{"!!not-base64!!"})
		if err == nil {
			t.Fatal("decodeAuthEntries with invalid base64 returned nil error, want error")
		}
		if !strings.Contains(err.Error(), "decode auth entry") {
			t.Errorf("error %q does not mention 'decode auth entry'", err.Error())
		}
	})

	// Error path: entry is valid base64 but its bytes are not a valid XDR
	// SorobanAuthorizationEntry (just random bytes that cannot unmarshal).
	t.Run("invalid XDR", func(t *testing.T) {
		garbage := base64.StdEncoding.EncodeToString([]byte("this is not xdr"))
		_, err := decodeAuthEntries([]string{garbage})
		if err == nil {
			t.Fatal("decodeAuthEntries with invalid XDR returned nil error, want error")
		}
		if !strings.Contains(err.Error(), "unmarshal auth entry") {
			t.Errorf("error %q does not mention 'unmarshal auth entry'", err.Error())
		}
	})
}

// TestInvokeAndSubmit_ErrorBranches covers how InvokeAndSubmit fails at the
// simulation step. The source account is read from a recorded
// getLedgerEntries response, so each case reaches simulateTransaction and
// gets the response it names.
func TestInvokeAndSubmit_ErrorBranches(t *testing.T) {
	// The disposable testnet signer the recorded account entry belongs to
	// (the same one TestPriceBook_Publish uses).
	signer, err := keypair.ParseFull("SBE7WEPVPEWTUGU2BV5UKXMATWS5P47HZQQ3VPCVCHMXK37UMS63DUFU")
	if err != nil {
		t.Fatalf("parse signer: %v", err)
	}
	account := loadFixtureRaw(t, "pricebook_publish_01_getledgerentries_account")

	tests := []struct {
		name         string
		simulateResp string
		wantError    string
		wantSimError bool
	}{
		{
			name:         "simulate rpc error",
			simulateResp: `{"jsonrpc":"2.0","id":1,"error":{"code":-32602,"message":"bad request"}}`,
			wantError:    "bad request",
		},
		{
			name:         "simulation failed",
			simulateResp: `{"jsonrpc":"2.0","id":1,"result":{"latestLedger":1000,"error":"contract panicked"}}`,
			wantError:    "contract panicked",
			wantSimError: true,
		},
		{
			name:         "simulation with no results",
			simulateResp: `{"jsonrpc":"2.0","id":1,"result":{"latestLedger":1000,"minResourceFee":"100","results":[]}}`,
			wantError:    "result",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req struct {
					Method string `json:"method"`
				}
				_ = json.NewDecoder(r.Body).Decode(&req)
				w.Header().Set("Content-Type", "application/json")
				switch req.Method {
				case "getLedgerEntries":
					_, _ = w.Write(account)
				case "simulateTransaction":
					_, _ = w.Write([]byte(tt.simulateResp))
				default:
					http.Error(w, "unexpected method "+req.Method, http.StatusInternalServerError)
				}
			}))
			defer srv.Close()

			client := NewClient(srv.URL, nil)
			_, _, err := InvokeAndSubmit(context.Background(), client, network.TestNetworkPassphrase, signer, realPriceBookContractID, "latest", nil)
			if err == nil {
				t.Fatalf("expected an error, got nil")
			}
			if !strings.Contains(err.Error(), tt.wantError) {
				t.Errorf("error %q does not contain %q", err.Error(), tt.wantError)
			}
			var simErr *ErrSimulationFailed
			if got := errors.As(err, &simErr); got != tt.wantSimError {
				t.Errorf("errors.As(*ErrSimulationFailed) = %v, want %v (error: %v)", got, tt.wantSimError, err)
			}
		})
	}
}

// TestFetchSequenceNumber covers the fetchSequenceNumber function and its branches (#493).
func TestFetchSequenceNumber(t *testing.T) {
	tests := []struct {
		name         string
		statusCode   int
		responseBody string
		fixture      string
		wantError    bool
	}{
		{
			// A recorded testnet getLedgerEntries response for a real
			// account (the signer TestPriceBook_Publish uses).
			name:       "success",
			statusCode: http.StatusOK,
			fixture:    "pricebook_publish_01_getledgerentries_account",
			wantError:  false,
		},
		{
			name:         "rpc error",
			statusCode:   http.StatusOK,
			responseBody: `{"jsonrpc":"2.0","id":1,"error":{"code":-32602,"message":"invalid request"}}`,
			wantError:    true,
		},
		{
			name:         "http error",
			statusCode:   http.StatusInternalServerError,
			responseBody: `internal server error`,
			wantError:    true,
		},
		{
			name:         "not found / empty entries",
			statusCode:   http.StatusOK,
			responseBody: `{"jsonrpc":"2.0","id":1,"result":{"latestLedger":4611230,"entries":[]}}`,
			wantError:    true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := []byte(tt.responseBody)
			if tt.fixture != "" {
				body = loadFixtureRaw(t, tt.fixture)
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tt.statusCode)
				_, _ = w.Write(body)
			}))
			defer srv.Close()

			signer, err := keypair.ParseFull("SBE7WEPVPEWTUGU2BV5UKXMATWS5P47HZQQ3VPCVCHMXK37UMS63DUFU")
			if err != nil {
				t.Fatalf("parse signer: %v", err)
			}
			client := NewClient(srv.URL, nil)
			seq, err := fetchSequenceNumber(context.Background(), client, signer.Address())
			if (err != nil) != tt.wantError {
				t.Errorf("fetchSequenceNumber() error = %v, wantError %v", err, tt.wantError)
			}
			if !tt.wantError && seq <= 0 {
				t.Errorf("fetchSequenceNumber() = %d, want the account's positive sequence number", seq)
			}
		})
	}
}
