package stellar

import (
	"strings"
	"testing"

	"github.com/stellar/go-stellar-sdk/xdr"
)

func TestDecodeUnitEnumVariant(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		val     xdr.ScVal
		want    string
		wantErr string
	}{
		{
			name: "valid single symbol vec",
			val:  ScvVec([]xdr.ScVal{ScvSymbol("Active")}),
			want: "Active",
		},
		{
			name:    "non-vec scval",
			val:     ScvSymbol("Active"),
			wantErr: "vec",
		},
		{
			name:    "void scval",
			val:     ScvVoid(),
			wantErr: "vec",
		},
		{
			name:    "empty vec",
			val:     ScvVec([]xdr.ScVal{}),
			wantErr: "unit enum vec has 0 items, want 1",
		},
		{
			name:    "vec with multiple items",
			val:     ScvVec([]xdr.ScVal{ScvSymbol("Active"), ScvSymbol("Extra")}),
			wantErr: "unit enum vec has 2 items, want 1",
		},
		{
			name:    "single element is not a symbol",
			val:     ScvVec([]xdr.ScVal{ScvVoid()}),
			wantErr: "sym",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := decodeUnitEnumVariant(tc.val)
			if tc.wantErr != "" {
				if err == nil {
					t.Fatalf("decodeUnitEnumVariant() error = nil, want substring %q", tc.wantErr)
				}
				if !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(tc.wantErr)) {
					t.Fatalf("decodeUnitEnumVariant() error = %q, want substring %q", err.Error(), tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("decodeUnitEnumVariant() unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("decodeUnitEnumVariant() = %q, want %q", got, tc.want)
			}
		})
	}
}
