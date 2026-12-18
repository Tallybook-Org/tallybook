package stellar

import (
	"errors"
	"strings"
	"testing"

	"github.com/stellar/go-stellar-sdk/xdr"
)

func TestDecodeStatus_Errors(t *testing.T) {
	tests := []struct {
		name      string
		in        xdr.ScVal
		wrongType *ErrWrongScValType // nil when the error is not a type mismatch
		wantMsg   string
	}{
		{
			name:      "not a vec",
			in:        ScvSymbol("Open"),
			wrongType: &ErrWrongScValType{Want: xdr.ScValTypeScvVec, Got: xdr.ScValTypeScvSymbol},
			wantMsg:   "decode status",
		},
		{name: "empty vec", in: ScvVec(nil), wantMsg: "has 0 items, want 1"},
		{
			name:    "too many items",
			in:      ScvVec([]xdr.ScVal{ScvSymbol("Open"), ScvSymbol("Open")}),
			wantMsg: "has 2 items, want 1",
		},
		{
			name:      "variant is not a symbol",
			in:        ScvVec([]xdr.ScVal{ScvString("Open")}),
			wrongType: &ErrWrongScValType{Want: xdr.ScValTypeScvSymbol, Got: xdr.ScValTypeScvString},
			wantMsg:   "decode status",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := decodeStatus(tt.in)
			if err == nil {
				t.Fatalf("decodeStatus = %q, want error", got)
			}
			if got != "" {
				t.Errorf("decodeStatus = %q on error, want empty", got)
			}
			if !strings.Contains(err.Error(), tt.wantMsg) {
				t.Errorf("error %q does not contain %q", err, tt.wantMsg)
			}
			if tt.wrongType != nil {
				var typeErr *ErrWrongScValType
				if !errors.As(err, &typeErr) {
					t.Fatalf("error %v is not an *ErrWrongScValType", err)
				}
				if *typeErr != *tt.wrongType {
					t.Errorf("got %+v, want %+v", *typeErr, *tt.wrongType)
				}
			}
		})
	}
}

func TestDecodeBytes32_Errors(t *testing.T) {
	tests := []struct {
		name      string
		in        xdr.ScVal
		wrongType bool
		wantMsg   string
	}{
		{name: "not bytes", in: ScvSymbol("x"), wrongType: true},
		{name: "empty", in: ScvBytes(nil), wantMsg: "expected 32 bytes, got 0"},
		{name: "one short", in: ScvBytes(make([]byte, 31)), wantMsg: "expected 32 bytes, got 31"},
		{name: "one long", in: ScvBytes(make([]byte, 33)), wantMsg: "expected 32 bytes, got 33"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := decodeBytes32(tt.in)
			if err == nil {
				t.Fatal("decodeBytes32 returned nil error")
			}
			if got != ([32]byte{}) {
				t.Errorf("decodeBytes32 = %x on error, want zero value", got)
			}
			if !strings.Contains(err.Error(), tt.wantMsg) {
				t.Errorf("error %q does not contain %q", err, tt.wantMsg)
			}
			var typeErr *ErrWrongScValType
			if errors.As(err, &typeErr) != tt.wrongType {
				t.Errorf("errors.As(*ErrWrongScValType) = %v, want %v (err: %v)", !tt.wrongType, tt.wrongType, err)
			}
		})
	}
}
