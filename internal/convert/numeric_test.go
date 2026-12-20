package convert

import (
	"math/big"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
)

func TestNumericToBigInt(t *testing.T) {
	tests := []struct {
		name    string
		in      pgtype.Numeric
		want    string
		wantErr bool
	}{
		{
			name:    "invalid is NULL and rejected",
			in:      pgtype.Numeric{},
			wantErr: true,
		},
		{
			name: "valid with nil Int is zero",
			in:   pgtype.Numeric{Valid: true},
			want: "0",
		},
		{
			name: "integer",
			in:   pgtype.Numeric{Int: big.NewInt(1000), Valid: true},
			want: "1000",
		},
		{
			name: "negative integer",
			in:   pgtype.Numeric{Int: big.NewInt(-42), Valid: true},
			want: "-42",
		},
		{
			name: "positive exponent is scaled",
			in:   pgtype.Numeric{Int: big.NewInt(1), Exp: 3, Valid: true},
			want: "1000",
		},
		{
			name:    "negative exponent is rejected",
			in:      pgtype.Numeric{Int: big.NewInt(1), Exp: -2, Valid: true},
			wantErr: true,
		},
		{
			name:    "NaN is rejected",
			in:      pgtype.Numeric{NaN: true, Valid: true},
			wantErr: true,
		},
		{
			name:    "positive infinity is rejected",
			in:      pgtype.Numeric{InfinityModifier: pgtype.Infinity, Valid: true},
			wantErr: true,
		},
		{
			name:    "negative infinity is rejected",
			in:      pgtype.Numeric{InfinityModifier: pgtype.NegativeInfinity, Valid: true},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := NumericToBigInt(tt.in)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("NumericToBigInt(%+v) = %v, want an error", tt.in, got)
				}
				if got != nil {
					t.Errorf("NumericToBigInt(%+v) returned %v alongside an error, want nil", tt.in, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("NumericToBigInt(%+v) returned unexpected error: %v", tt.in, err)
			}
			if got.String() != tt.want {
				t.Errorf("NumericToBigInt(%+v) = %v, want %s", tt.in, got, tt.want)
			}
		})
	}
}
