package stellar

import (
	"strings"
	"testing"

	"github.com/stellar/go-stellar-sdk/strkey"
)

func TestAccountIDFromAddress(t *testing.T) {
	const account = "GAAACAQDAQCQMBYIBEFAWDANBYHRAEISCMKBKFQXDAMRUGY4DUPB7JZX"

	tests := []struct {
		name    string
		address string
		wantErr string
	}{
		{name: "account", address: account},
		{name: "empty", address: "", wantErr: "decode strkey address"},
		{name: "bad checksum", address: account[:len(account)-1] + "A", wantErr: "decode strkey address"},
		{name: "contract address", address: "CDLZFC3SYJYDZT7K67VZ75HPJVIEUVNIXF47ZG2FB2RMQQVU2HHGCYSC", wantErr: "is not a valid G... account address"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := accountIDFromAddress(tt.address)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error = %v, want it to contain %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("accountIDFromAddress returned unexpected error: %v", err)
			}
			want := strkey.MustDecode(strkey.VersionByteAccountID, tt.address)
			if got.Ed25519 == nil || string(got.Ed25519[:]) != string(want) {
				t.Errorf("account id = %+v, want the key encoded by %s", got, tt.address)
			}
		})
	}
}
