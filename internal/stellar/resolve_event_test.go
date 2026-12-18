package stellar

import (
	"errors"
	"math/big"
	"strings"
	"testing"

	"github.com/stellar/go-stellar-sdk/xdr"
)

func TestDecodeStatementResolveEvent_Errors(t *testing.T) {
	operator, err := ScvAddress("GAAACAQDAQCQMBYIBEFAWDANBYHRAEISCMKBKFQXDAMRUGY4DUPB7JZX")
	if err != nil {
		t.Fatalf("ScvAddress: %v", err)
	}
	consumer, err := ScvAddress("GCWV2YQTXWP72QTU5YX5FM237RCHY6REV6BL6TKBEFCQ5R2QCTX67VUG")
	if err != nil {
		t.Fatalf("ScvAddress: %v", err)
	}
	amount, err := ScvI128(big.NewInt(500))
	if err != nil {
		t.Fatalf("ScvI128: %v", err)
	}
	valid := []xdr.ScVal{operator, consumer, ScvU64(7), ScvBytes(make([]byte, 32)), amount}

	encode := func(t *testing.T, v xdr.ScVal) string {
		t.Helper()
		s, err := MarshalScValBase64(v)
		if err != nil {
			t.Fatalf("MarshalScValBase64: %v", err)
		}
		return s
	}
	// with returns the valid event with field i replaced by v.
	with := func(t *testing.T, i int, v xdr.ScVal) string {
		t.Helper()
		items := append([]xdr.ScVal(nil), valid...)
		items[i] = v
		return encode(t, ScvVec(items))
	}

	tests := []struct {
		name  string
		value func(t *testing.T) string
		want  string
	}{
		{name: "not base64", value: func(*testing.T) string { return "!!!" }, want: "decode statement resolve event"},
		{name: "not a vec", value: func(t *testing.T) string { return encode(t, ScvU32(1)) }, want: "decode event value as vec"},
		{name: "too few fields", value: func(t *testing.T) string { return encode(t, ScvVec(valid[:4])) }, want: "event has 4 fields, want 5"},
		{name: "operator", value: func(t *testing.T) string { return with(t, 0, ScvU32(1)) }, want: "field 0 (operator)"},
		{name: "consumer", value: func(t *testing.T) string { return with(t, 1, ScvU32(1)) }, want: "field 1 (consumer)"},
		{name: "seq", value: func(t *testing.T) string { return with(t, 2, ScvU32(1)) }, want: "field 2 (seq)"},
		{name: "resolution hash type", value: func(t *testing.T) string { return with(t, 3, ScvU32(1)) }, want: "field 3 (resolution_hash)"},
		{name: "resolution hash length", value: func(t *testing.T) string { return with(t, 3, ScvBytes(make([]byte, 31))) }, want: "expected 32 bytes, got 31"},
		{name: "amount credited", value: func(t *testing.T) string { return with(t, 4, ScvU32(1)) }, want: "field 4 (amount_credited)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// The decoder defines no sentinel, so match the context it adds
			// and check the cause is wrapped rather than flattened.
			got, err := DecodeStatementResolveEvent(tt.value(t))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want it to contain %q", err, tt.want)
			}
			if errors.Unwrap(err) == nil {
				t.Errorf("error %v does not wrap its cause", err)
			}
			if got != nil {
				t.Errorf("event = %+v, want nil", got)
			}
		})
	}
}
