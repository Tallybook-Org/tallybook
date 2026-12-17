package main

import (
	"context"
	"strings"
	"testing"
)

// TestRun_ErrorPaths covers run()'s early error returns — the branches the
// happy-path smoke test (TestRun_StartsAndStaysUpUntilCancelled) never
// reaches because it supplies a fully valid environment. Each case starts
// from that same valid environment (setSmokeTestEnv) and corrupts exactly
// one input, so the error asserted is the one that input causes and not a
// side effect of missing configuration.
//
// run() wraps these failures with fmt.Errorf context strings rather than
// package-level sentinels (config and the keypair parse have none to match
// with errors.Is), so each case asserts the wrapping context that is
// stable by construction — "load config", "apply migrations", "parse
// operator signing key" — not an incidental substring of the underlying
// driver message.
func TestRun_ErrorPaths(t *testing.T) {
	tests := []struct {
		name string
		// corrupt mutates the already-valid smoke environment to trigger
		// exactly one failure.
		corrupt func(t *testing.T)
		// needsPostgres is true when the failure is reached only after
		// migrations succeed, so the case must run against real Postgres
		// (and is skipped, like every other DB test here, when it is
		// unreachable locally — CI always has it).
		needsPostgres bool
		wantSubstr    string
	}{
		{
			name: "invalid configuration is rejected before any database work",
			// A malformed RPC URL fails config.LoadEnv's URL validation,
			// so run() returns before it ever touches Postgres.
			corrupt:       func(t *testing.T) { t.Setenv("TB_STELLAR_RPC_URL", "not-a-url") },
			needsPostgres: false,
			wantSubstr:    "load config",
		},
		{
			name: "an unreachable database fails at migration",
			// A well-formed URL (so config accepts it) pointing at a port
			// nothing listens on: pgxpool.New is lazy and succeeds, and the
			// failure surfaces when Migrate opens the first connection.
			corrupt: func(t *testing.T) {
				t.Setenv("TB_DATABASE_URL", "postgres://tallybook:tallybook@localhost:5999/tallybook?sslmode=disable")
			},
			needsPostgres: false,
			wantSubstr:    "apply migrations",
		},
		{
			name: "an unparseable operator secret is rejected after migration",
			// Config stores TB_OPERATOR_SECRET verbatim (source=env) without
			// parsing it, so this passes LoadEnv and only fails at
			// keypair.ParseFull — which run() reaches only once migrations
			// have already succeeded, hence the Postgres requirement.
			corrupt:       func(t *testing.T) { t.Setenv("TB_OPERATOR_SECRET", "SNOTAVALIDSEEDVALUE") },
			needsPostgres: true,
			wantSubstr:    "parse operator signing key",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.needsPostgres {
				pingPostgresOrSkip(t)
			}
			setSmokeTestEnv(t)
			tt.corrupt(t)

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			err := run(ctx)
			if err == nil {
				t.Fatal("run() returned nil error, want a startup failure")
			}
			if !strings.Contains(err.Error(), tt.wantSubstr) {
				t.Errorf("run() error = %q, want it to contain %q", err, tt.wantSubstr)
			}
		})
	}
}
