package stellar

import (
	"strings"
	"testing"

	"github.com/stellar/go-stellar-sdk/xdr"
)

func TestDecodeProtocol(t *testing.T) {
	tests := []struct {
		name    string
		value   xdr.ScVal
		want    Protocol
		wantErr string
	}{
		{name: "x402", value: scvProtocol(ProtocolX402), want: ProtocolX402},
		{name: "mpp session", value: scvProtocol(ProtocolMppSession), want: ProtocolMppSession},
		{name: "not a vec", value: ScvU32(1), wantErr: "decode protocol"},
		{name: "empty vec", value: ScvVec(nil), wantErr: "unit enum vec has 0 items, want 1"},
		{name: "two items", value: ScvVec([]xdr.ScVal{ScvSymbol("X402"), ScvSymbol("X402")}), wantErr: "unit enum vec has 2 items, want 1"},
		{name: "not a symbol", value: ScvVec([]xdr.ScVal{ScvU32(1)}), wantErr: "decode protocol"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := decodeProtocol(tt.value)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error = %v, want it to contain %q", err, tt.wantErr)
				}
			} else if err != nil {
				t.Fatalf("decodeProtocol returned unexpected error: %v", err)
			}
			if got != tt.want {
				t.Errorf("protocol = %q, want %q", got, tt.want)
			}
		})
	}
}
