package settle

import (
	"context"
	"errors"
	"math/big"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

// TestReconcileSubmitting_Errors breaks one database step at a time, in a
// database private to the subtest, and asserts each failure is returned.
func TestReconcileSubmitting_Errors(t *testing.T) {
	// replaceSettlements swaps the table for a view, the only way to make
	// the read hand back data the real schema forbids.
	replaceSettlements := func(query string) []string {
		return []string{
			`ALTER TABLE settlements RENAME TO settlements_real`,
			`CREATE VIEW settlements AS ` + query,
		}
	}
	rejectStatus := func(status string) []string {
		return []string{
			`ALTER TABLE settlements ADD CONSTRAINT test_reject CHECK (status <> '` + status + `')`,
		}
	}
	errRPC := errors.New("rpc unavailable")

	tests := []struct {
		name       string
		setup      []string
		cancel     bool
		reader     *fakeWithdrawnReader
		wantErr    string
		wantIs     error
		wantPgCode string
	}{
		{
			name:    "query",
			cancel:  true,
			reader:  &fakeWithdrawnReader{withdrawn: big.NewInt(500)},
			wantErr: "query",
			wantIs:  context.Canceled,
		},
		{
			name:    "scan",
			setup:   replaceSettlements(`SELECT 'x'::text AS id, 1::numeric AS cumulative_amount, channel, status FROM settlements_real`),
			reader:  &fakeWithdrawnReader{withdrawn: big.NewInt(500)},
			wantErr: "scan",
		},
		{
			name:    "null amount",
			setup:   replaceSettlements(`SELECT id, NULL::numeric AS cumulative_amount, channel, status FROM settlements_real`),
			reader:  &fakeWithdrawnReader{withdrawn: big.NewInt(500)},
			wantErr: "numeric value is NULL",
		},
		{
			name:       "row iteration",
			setup:      replaceSettlements(`SELECT id, cumulative_amount / (id - id) AS cumulative_amount, channel, status FROM settlements_real`),
			reader:     &fakeWithdrawnReader{withdrawn: big.NewInt(500)},
			wantErr:    "reconcile submitting",
			wantPgCode: "22012", // division_by_zero
		},
		{
			name:    "live withdrawn read",
			reader:  &fakeWithdrawnReader{err: errRPC},
			wantErr: "read live withdrawn",
			wantIs:  errRPC,
		},
		{
			name:       "mark confirmed",
			setup:      rejectStatus("confirmed"),
			reader:     &fakeWithdrawnReader{withdrawn: big.NewInt(500)},
			wantErr:    "mark confirmed",
			wantPgCode: "23514", // check_violation
		},
		{
			name:       "mark failed",
			setup:      rejectStatus("failed"),
			reader:     &fakeWithdrawnReader{withdrawn: big.NewInt(0)},
			wantErr:    "mark failed",
			wantPgCode: "23514",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pool := testSettlePool(t)
			insertTestChannel(t, pool, testChannel, "open", 0, nil, nil)
			if _, err := pool.Exec(context.Background(),
				`INSERT INTO settlements (channel, cumulative_amount, status) VALUES ($1, $2, 'submitting')`,
				testChannel, int64(500),
			); err != nil {
				t.Fatalf("insert submitting row: %v", err)
			}
			for _, statement := range tt.setup {
				if _, err := pool.Exec(context.Background(), statement); err != nil {
					t.Fatalf("setup %q: %v", statement, err)
				}
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tt.cancel {
				cancel()
			}

			resolved, err := NewSubmitter(pool).ReconcileSubmitting(ctx, testChannel, tt.reader)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("error = %v, want it to contain %q", err, tt.wantErr)
			}
			if tt.wantIs != nil && !errors.Is(err, tt.wantIs) {
				t.Errorf("error = %v, want it to wrap %v", err, tt.wantIs)
			}
			if tt.wantPgCode != "" {
				var pgErr *pgconn.PgError
				if !errors.As(err, &pgErr) || pgErr.Code != tt.wantPgCode {
					t.Errorf("error = %v, want postgres code %s", err, tt.wantPgCode)
				}
			}
			if len(resolved) != 0 {
				t.Errorf("resolved = %+v, want none", resolved)
			}
		})
	}
}
