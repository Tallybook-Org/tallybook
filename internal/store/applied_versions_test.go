package store

import (
	"context"
	"strings"
	"testing"
)

// TestAppliedVersions_ErrorPaths exercises appliedVersions' error returns
// directly. Its happy path (reading an existing, well-formed
// schema_migrations table) is already covered by every Migrate test that
// runs against a migrated database; what those never reach are the two
// error returns, because by the time Migrate calls appliedVersions it has
// just created the tracking table itself and controls its shape.
//
// Both cases acquire a real *pgxpool.Conn from a throwaway database — the
// same type appliedVersions takes in production — and run entirely without
// Migrate, so each failure is driven in isolation. They need Postgres and
// skip (via testPool) when it is unreachable locally, like every other DB
// test in this package.
func TestAppliedVersions_ErrorPaths(t *testing.T) {
	t.Run("query fails when the tracking table is absent", func(t *testing.T) {
		pool := testPool(t) // a fresh database with no migrations applied yet
		ctx := context.Background()

		conn, err := pool.Acquire(ctx)
		if err != nil {
			t.Fatalf("acquire connection: %v", err)
		}
		defer conn.Release()

		if _, err := appliedVersions(ctx, conn); err == nil {
			t.Fatal("appliedVersions returned nil error with no schema_migrations table, want a query error")
		} else if !strings.Contains(err.Error(), "query applied migrations") {
			t.Errorf("appliedVersions error = %q, want it to contain %q", err, "query applied migrations")
		}
	})

	t.Run("scan fails when a version is not an integer", func(t *testing.T) {
		pool := testPool(t)
		ctx := context.Background()

		conn, err := pool.Acquire(ctx)
		if err != nil {
			t.Fatalf("acquire connection: %v", err)
		}
		defer conn.Release()

		// A schema_migrations whose version column is text, holding a value
		// that cannot scan into the int the function reads. This is not a
		// shape Migrate ever creates — it is exactly the corruption the
		// scan-error return exists to catch.
		if _, err := conn.Exec(ctx, `CREATE TABLE schema_migrations (version TEXT NOT NULL)`); err != nil {
			t.Fatalf("create text-version table: %v", err)
		}
		if _, err := conn.Exec(ctx, `INSERT INTO schema_migrations (version) VALUES ('not-an-integer')`); err != nil {
			t.Fatalf("insert non-integer version: %v", err)
		}

		if _, err := appliedVersions(ctx, conn); err == nil {
			t.Fatal("appliedVersions returned nil error for a non-integer version, want a scan error")
		} else if !strings.Contains(err.Error(), "scan applied migration version") {
			t.Errorf("appliedVersions error = %q, want it to contain %q", err, "scan applied migration version")
		}
	})
}
