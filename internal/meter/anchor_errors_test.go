package meter

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestAnchorMarkFunctions_Errors(t *testing.T) {
	marks := []struct {
		name    string
		wantMsg string
		call    func(context.Context, *Anchorer) error
	}{
		{
			name:    "markAttemptConfirmed",
			wantMsg: "mark attempt 7 confirmed",
			call: func(ctx context.Context, a *Anchorer) error {
				return a.markAttemptConfirmed(ctx, 7, 1, "hash")
			},
		},
		{
			name:    "markAttemptFailed",
			wantMsg: "mark attempt 7 failed",
			call: func(ctx context.Context, a *Anchorer) error {
				return a.markAttemptFailed(ctx, 7, "rejected")
			},
		},
		{
			name:    "markPeriodAnchored",
			wantMsg: "mark period 7 anchored",
			call: func(ctx context.Context, a *Anchorer) error {
				return a.markPeriodAnchored(ctx, 7, 1)
			},
		},
	}
	for _, m := range marks {
		t.Run(m.name, func(t *testing.T) {
			pool := testMeterPool(t)
			a := NewAnchorer(pool)

			t.Run("cancelled context", func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				cancel()
				err := m.call(ctx, a)
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("got %v, want context.Canceled", err)
				}
				if !strings.Contains(err.Error(), m.wantMsg) {
					t.Errorf("error %q does not contain %q", err, m.wantMsg)
				}
			})

			t.Run("closed pool", func(t *testing.T) {
				pool.Close()
				err := m.call(context.Background(), a)
				if err == nil {
					t.Fatal("got nil error on a closed pool")
				}
				if !strings.Contains(err.Error(), m.wantMsg) {
					t.Errorf("error %q does not contain %q", err, m.wantMsg)
				}
			})
		})
	}
}

// insertOpenPeriod inserts an open x402 period for testScope.
func insertOpenPeriod(t *testing.T, pool *pgxpool.Pool, priceVersion, periodStart uint32) {
	t.Helper()
	_, err := pool.Exec(context.Background(), `
		INSERT INTO periods (operator, consumer, protocol, price_version, period_start, status)
		VALUES ($1, $2, 'x402', $3, $4, 'open')`,
		testOperator, testConsumer, priceVersion, periodStart)
	if err != nil {
		t.Fatalf("insert open period: %v", err)
	}
}

func TestEnsureOpenPeriod_Errors(t *testing.T) {
	// threeVersionMeterCatalog's first version is effective at ledger 1000.
	const afterAllVersions = 1_000_000

	cancelled, cancel := context.WithCancel(context.Background())
	cancel()

	tests := []struct {
		name    string
		ctx     context.Context
		ledger  uint32
		setup   func(*testing.T, *pgxpool.Pool)
		wantIs  error
		wantMsg string
	}{
		{
			name:    "no version at ledger",
			ctx:     context.Background(),
			ledger:  1,
			wantIs:  ErrNoVersionAt,
			wantMsg: "ensure open period",
		},
		{
			name:    "find open period fails",
			ctx:     cancelled,
			ledger:  afterAllVersions,
			wantIs:  context.Canceled,
			wantMsg: "find open period",
		},
		{
			name:   "recorded version missing from catalog",
			ctx:    context.Background(),
			ledger: afterAllVersions,
			setup: func(t *testing.T, pool *pgxpool.Pool) {
				insertOpenPeriod(t, pool, 99, 1000)
			},
			wantMsg: "catalog has no version after 99",
		},
		{
			name:   "boundary before period start",
			ctx:    context.Background(),
			ledger: afterAllVersions,
			setup: func(t *testing.T, pool *pgxpool.Pool) {
				insertOpenPeriod(t, pool, 1, afterAllVersions)
			},
			wantMsg: fmt.Sprintf("is before period_start %d", afterAllVersions),
		},
		{
			name:   "close period fails",
			ctx:    context.Background(),
			ledger: afterAllVersions,
			setup: func(t *testing.T, pool *pgxpool.Pool) {
				insertOpenPeriod(t, pool, 1, 1000)
				// testMeterPool's database is private to this subtest, so
				// a trigger that rejects updates affects nothing else.
				_, err := pool.Exec(context.Background(), `
					CREATE FUNCTION reject_update() RETURNS trigger LANGUAGE plpgsql
					AS $$ BEGIN RAISE EXCEPTION 'update rejected'; END $$;
					CREATE TRIGGER reject_update BEFORE UPDATE ON periods
					FOR EACH ROW EXECUTE FUNCTION reject_update();`)
				if err != nil {
					t.Fatalf("install trigger: %v", err)
				}
			},
			wantMsg: "update rejected",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pool := testMeterPool(t)
			if tt.setup != nil {
				tt.setup(t, pool)
			}

			p, err := NewPeriodCloser(pool).EnsureOpenPeriod(tt.ctx, testScope(), tt.ledger, threeVersionMeterCatalog(t))
			if err == nil {
				t.Fatalf("EnsureOpenPeriod = %+v, want error", p)
			}
			if p != nil {
				t.Errorf("got a non-nil period alongside an error: %+v", p)
			}
			if tt.wantIs != nil && !errors.Is(err, tt.wantIs) {
				t.Errorf("errors.Is(%v, %v) = false", err, tt.wantIs)
			}
			if !strings.Contains(err.Error(), tt.wantMsg) {
				t.Errorf("error %q does not contain %q", err, tt.wantMsg)
			}
		})
	}
}
