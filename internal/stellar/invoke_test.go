package stellar

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/stellar/go-stellar-sdk/keypair"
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
