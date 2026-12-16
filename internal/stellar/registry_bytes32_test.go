package stellar

import (
	"errors"
	"testing"

	"github.com/stellar/go-stellar-sdk/xdr"
)

func TestDecodeBytes32(t *testing.T) {
	hash := [32]byte{0: 0x01, 15: 0x80, 31: 0xff}
	tests := []struct {
		name          string
		value         xdr.ScVal
		want          [32]byte
		wantTypeError bool
		wantErr       string
	}{
		{name: "exact length", value: ScvBytes(hash[:]), want: hash},
		{name: "wrong type", value: ScvU32(32), wantTypeError: true},
		{name: "one byte short", value: ScvBytes(hash[:31]), wantErr: "stellar: expected 32 bytes, got 31"},
		{name: "one byte long", value: ScvBytes(append(hash[:], 0x02)), wantErr: "stellar: expected 32 bytes, got 33"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := decodeBytes32(tt.value)
			switch {
			case tt.wantTypeError:
				var typeErr *ErrWrongScValType
				if !errors.As(err, &typeErr) {
					t.Fatalf("decodeBytes32 error = %v, want *ErrWrongScValType", err)
				}
				if typeErr.Want != xdr.ScValTypeScvBytes || typeErr.Got != tt.value.Type {
					t.Errorf("type error = %v, want Bytes and got %v", typeErr, tt.value.Type)
				}
			case tt.wantErr != "":
				if err == nil || err.Error() != tt.wantErr {
					t.Errorf("decodeBytes32 error = %v, want %q", err, tt.wantErr)
				}
			case err != nil:
				t.Fatalf("decodeBytes32: %v", err)
			}
			if got != tt.want {
				t.Errorf("decodeBytes32 = %x, want %x", got, tt.want)
			}
		})
	}
}
