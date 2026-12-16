package stellar

import (
	"errors"
	"strings"
	"testing"

	"github.com/stellar/go-stellar-sdk/xdr"
)

func TestDecodeStatus(t *testing.T) {
	tests := []struct {
		name        string
		value       xdr.ScVal
		want        Status
		wantTypeErr *ErrWrongScValType
		wantErr     string
	}{
		{
			name:  "disputed",
			value: ScvVec([]xdr.ScVal{ScvSymbol("Disputed")}),
			want:  StatusDisputed,
		},
		{
			name:        "bare symbol",
			value:       ScvSymbol("Disputed"),
			wantTypeErr: &ErrWrongScValType{Want: xdr.ScValTypeScvVec, Got: xdr.ScValTypeScvSymbol},
		},
		{
			name:    "empty vector",
			value:   ScvVec(nil),
			wantErr: "decode status: stellar: unit enum vec has 0 items, want 1",
		},
		{
			name:    "extra item",
			value:   ScvVec([]xdr.ScVal{ScvSymbol("Disputed"), ScvU32(1)}),
			wantErr: "decode status: stellar: unit enum vec has 2 items, want 1",
		},
		{
			name:        "string instead of symbol",
			value:       ScvVec([]xdr.ScVal{ScvString("Disputed")}),
			wantTypeErr: &ErrWrongScValType{Want: xdr.ScValTypeScvSymbol, Got: xdr.ScValTypeScvString},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := decodeStatus(tt.value)
			switch {
			case tt.wantTypeErr != nil:
				var typeErr *ErrWrongScValType
				if !errors.As(err, &typeErr) {
					t.Fatalf("decodeStatus error = %v, want *ErrWrongScValType", err)
				}
				if *typeErr != *tt.wantTypeErr || !strings.HasPrefix(err.Error(), "decode status: ") {
					t.Errorf("decodeStatus error = %v, want decode status: %v", err, tt.wantTypeErr)
				}
			case tt.wantErr != "":
				if err == nil || err.Error() != tt.wantErr {
					t.Errorf("decodeStatus error = %v, want %q", err, tt.wantErr)
				}
			case err != nil:
				t.Fatalf("decodeStatus: %v", err)
			}
			if got != tt.want {
				t.Errorf("decodeStatus = %q, want %q", got, tt.want)
			}
		})
	}
}
