package meter

import (
	"context"
	"errors"
	"math/big"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

// insertAnchoredPeriodMissingSeq inserts a periods row whose status is
// 'anchored' but whose statement_seq is NULL — a state the schema permits
// (no CHECK ties the two together, unlike anchor_attempts) and which
// AnchorPeriod treats as corruption rather than dereferencing the nil seq.
// period_end and closed_at are set because periods_closed_fields requires
// them for any non-open status.
func insertAnchoredPeriodMissingSeq(t *testing.T, pool *pgxpool.Pool, periodStart, periodEnd uint32) int64 {
	t.Helper()
	var id int64
	err := pool.QueryRow(context.Background(), `
		INSERT INTO periods (operator, consumer, protocol, price_version, period_start, period_end, status, closed_at, statement_seq)
		VALUES ($1, $2, 'x402', 1, $3, $4, 'anchored', now(), NULL)
		RETURNING id`,
		testOperator, testConsumer, periodStart, periodEnd,
	).Scan(&id)
	if err != nil {
		t.Fatalf("insert anchored period with null statement_seq: %v", err)
	}
	return id
}

// TestAnchorPeriod_ErrorPaths covers AnchorPeriod error returns the
// existing suite does not reach. The happy path, ErrPeriodNotClosed,
// ErrPeriodEmpty, the already-anchored idempotent path, ErrAnchorInFlight,
// and the permanent/transient submit failures are all covered elsewhere;
// these are the remaining reachable error returns.
//
// Two error returns in this function are unreachable by construction and
// are deliberately not tested here: "status is closed but period_end is
// unset" (the periods_closed_fields CHECK forbids a closed row without
// period_end) and "attempt is confirmed but has no statement_seq" (the
// anchor_attempts_confirmed_requires_fields CHECK forbids it). Driving
// either would mean first disabling the very constraint that makes it
// unreachable, which tests nothing real.
func TestAnchorPeriod_ErrorPaths(t *testing.T) {
	t.Run("a missing period is reported, not anchored", func(t *testing.T) {
		pool := testMeterPool(t)
		fake := &fakeAnchorSubmitter{seq: 1, hash: "h"}
		a := NewAnchorer(pool)

		if _, err := a.AnchorPeriod(context.Background(), 999999, nil, fake, "CTOKEN", big.NewInt(0)); err == nil {
			t.Fatal("AnchorPeriod returned nil error for a non-existent period")
		}
		if len(fake.calls) != 0 {
			t.Error("Anchor was called for a period that does not exist")
		}
	})

	t.Run("an anchored period with no statement_seq is corruption, not success", func(t *testing.T) {
		pool := testMeterPool(t)
		periodID := insertAnchoredPeriodMissingSeq(t, pool, 1000, 1999)

		fake := &fakeAnchorSubmitter{seq: 1, hash: "h"}
		a := NewAnchorer(pool)

		_, err := a.AnchorPeriod(context.Background(), periodID, nil, fake, "CTOKEN", big.NewInt(0))
		if err == nil {
			t.Fatal("AnchorPeriod returned nil error for an anchored period with a null statement_seq")
		}
		if !strings.Contains(err.Error(), "status is anchored but statement_seq is unset") {
			t.Errorf("error = %q, want it to report the missing statement_seq", err)
		}
		if len(fake.calls) != 0 {
			t.Error("Anchor was called while finalizing a supposedly-anchored period")
		}
	})

	t.Run("a failure looking up the active attempt is surfaced", func(t *testing.T) {
		pool := testMeterPool(t)
		periodID := insertClosedPeriod(t, pool, "x402", 1, 1000, 1999)
		insertAnchorTestRequest(t, pool, periodID, 1, 3, 1000, 1, 1500)

		// Remove the table findActiveAttempt reads so its query fails with
		// something other than "no rows" — the branch that distinguishes a
		// real lookup error from the ordinary "no active attempt" case.
		if _, err := pool.Exec(context.Background(), `DROP TABLE anchor_attempts`); err != nil {
			t.Fatalf("drop anchor_attempts: %v", err)
		}

		fake := &fakeAnchorSubmitter{seq: 1, hash: "h"}
		a := NewAnchorer(pool)

		_, err := a.AnchorPeriod(context.Background(), periodID, nil, fake, "CTOKEN", big.NewInt(1000))
		if err == nil {
			t.Fatal("AnchorPeriod returned nil error when the active-attempt lookup could not run")
		}
		if !strings.Contains(err.Error(), "find active attempt") {
			t.Errorf("error = %q, want it to come from the active-attempt lookup", err)
		}
		if errors.Is(err, ErrPeriodEmpty) || errors.Is(err, ErrPeriodNotClosed) {
			t.Errorf("error = %q, want the lookup failure, not a period-state sentinel", err)
		}
		if len(fake.calls) != 0 {
			t.Error("Anchor was called after the active-attempt lookup failed")
		}
	})
}
