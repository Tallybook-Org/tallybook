package meter

import (
	"context"
	"strings"
	"testing"
)

// TestFetchRequests_QueryError covers the branch where pool.Query itself
// returns an error. A context cancelled before the call is the cleanest way
// to trigger this without network manipulation: pgx refuses a cancelled
// context before opening a connection.
//
// The other error branches in fetchRequests (rows.Scan failure,
// convert.NumericToBigInt failure, the len != 32 check, and rows.Err) are
// protected by the database schema's own CHECK constraints
// (requests_request_id_length, requests_endpoint_hash_length) and NOT NULL
// constraints, so they cannot be triggered through any correctly-migrated
// test database. They are intentionally left uncovered rather than tested
// with workarounds that would require bypassing database-level constraints.
func TestFetchRequests_QueryError(t *testing.T) {
	pool := testMeterPool(t)
	a := NewAnchorer(pool)

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // already cancelled

	_, err := a.fetchRequests(ctx, 1)
	if err == nil {
		t.Fatal("fetchRequests returned nil error for a cancelled context, want error")
	}
	if !strings.Contains(err.Error(), "meter: anchor: fetch requests for period") {
		t.Errorf("error = %v, want 'meter: anchor: fetch requests for period' prefix", err)
	}
}
