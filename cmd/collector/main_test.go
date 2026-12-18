package main

import (
	"context"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

// setSmokeTestEnv sets a complete, valid environment for run() using
// t.Setenv (automatically restored when the test ends), pointed at the
// same local docker-compose Postgres every other package's own
// integration tests use. TB_OPERATOR_SECRET must be a real, parseable
// ed25519 seed here (unlike a plain config-validation test) — the
// collector signs the anchor transactions it submits with it.
func setSmokeTestEnv(t *testing.T, addr string) {
	t.Helper()
	env := map[string]string{
		"TB_DATABASE_URL":           "postgres://tallybook:tallybook@localhost:5433/tallybook?sslmode=disable",
		"TB_STELLAR_RPC_URL":        "https://soroban-testnet.stellar.org",
		"TB_NETWORK_PASSPHRASE":     "Test SDF Network ; September 2015",
		"TB_PRICE_BOOK_ID":          "C" + strings.Repeat("B", 55),
		"TB_STATEMENT_REGISTRY_ID":  "C" + strings.Repeat("D", 55),
		"TB_OPERATOR_ADDRESS":       "G" + strings.Repeat("A", 55),
		"TB_OPERATOR_SECRET_SOURCE": "env",
		// A real, syntactically valid (but unfunded, disposable) testnet
		// seed — the same one cmd/settler's own smoke test uses — not a
		// real secret.
		"TB_OPERATOR_SECRET":       "SAQJHZ3ZUNSHQB2CWYRGD5JKTJW6YDSCGIFOKHAPESG3DCURKQ4ZTZYM",
		"TB_SAFETY_MARGIN_LEDGERS": "1440",
		"TB_MAX_EXPOSURE":          "10000000",
		"TB_MAX_EXPOSURE_AGE":      "24h",
		"TB_PERIOD_DURATION":       "720h",
		"TB_SETTLER_TICK":          "30s",
		"TB_INDEXER_START_LEDGER":  "4590000",
		"TB_COLLECTOR_ADDR":        addr,
		"TB_LOG_LEVEL":             "info",
	}
	for k, v := range env {
		t.Setenv(k, v)
	}
}

func pingPostgresOrSkip(t *testing.T) {
	t.Helper()
	conn, err := net.DialTimeout("tcp", "localhost:5433", 3*time.Second)
	if err != nil {
		t.Skipf("skipping: cannot reach local postgres (is `docker compose up -d` running?): %v", err)
	}
	conn.Close()
}

// TestRun_ReturnsErrorOnMissingConfig covers the first error path in run():
// config.LoadEnv failing when required environment variables are absent.
// No external services are needed — the error is detected before any
// connection is opened.
func TestRun_ReturnsErrorOnMissingConfig(t *testing.T) {
	// Ensure no tallybook env vars are set for this test.
	for _, key := range []string{
		"TB_DATABASE_URL", "TB_STELLAR_RPC_URL", "TB_NETWORK_PASSPHRASE",
		"TB_PRICE_BOOK_ID", "TB_STATEMENT_REGISTRY_ID", "TB_OPERATOR_ADDRESS",
		"TB_OPERATOR_SECRET_SOURCE", "TB_OPERATOR_SECRET",
		"TB_SAFETY_MARGIN_LEDGERS", "TB_MAX_EXPOSURE", "TB_MAX_EXPOSURE_AGE",
		"TB_PERIOD_DURATION", "TB_SETTLER_TICK", "TB_INDEXER_START_LEDGER",
		"TB_COLLECTOR_ADDR", "TB_LOG_LEVEL",
	} {
		t.Setenv(key, "")
	}
	err := run(context.Background())
	if err == nil {
		t.Fatal("run() returned nil error with no config env vars set")
	}
}

// TestRun_ReturnsErrorOnUnreachableDatabase covers the DB-connection error
// path in run(): store.Migrate fails when the configured database URL is
// unreachable. Config loading and keypair parsing succeed; the error
// appears at the migration step, before any network or HTTP work begins.
func TestRun_ReturnsErrorOnUnreachableDatabase(t *testing.T) {
	pingPostgresOrSkip(t)
	const addr = "127.0.0.1:18081"
	setSmokeTestEnv(t, addr)
	// Override the DB URL with one that cannot be reached so Migrate fails.
	t.Setenv("TB_DATABASE_URL", "postgres://nobody:nobody@127.0.0.1:19999/nonexistent?sslmode=disable&connect_timeout=1")

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	err := run(ctx)
	if err == nil {
		t.Fatal("run() returned nil error with an unreachable database")
	}
}

// TestRun_ReturnsErrorOnInvalidOperatorSecret covers the keypair-parsing
// error path in run(): keypair.ParseFull returns an error when the secret
// is not a valid ed25519 seed. Config loading and DB migration succeed;
// the error appears at the signing-key step.
func TestRun_ReturnsErrorOnInvalidOperatorSecret(t *testing.T) {
	pingPostgresOrSkip(t)
	const addr = "127.0.0.1:18082"
	setSmokeTestEnv(t, addr)
	t.Setenv("TB_OPERATOR_SECRET", "SNOT-A-VALID-SEED")

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	err := run(ctx)
	if err == nil {
		t.Fatal("run() returned nil error with an invalid operator secret")
	}
}

// TestRun_StartsAndStaysUpUntilCancelled is the smoke test: run() against
// real local Postgres must not exit on its own — it should still be
// serving /healthz when the test cancels its context, and then shut down
// cleanly rather than hanging or erroring.
func TestRun_StartsAndStaysUpUntilCancelled(t *testing.T) {
	pingPostgresOrSkip(t)

	const addr = "127.0.0.1:18080"
	setSmokeTestEnv(t, addr)

	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() { errCh <- run(ctx) }()

	// Give the server a moment to come up, then confirm it's actually
	// serving before deciding it "didn't immediately exit."
	var lastErr error
	up := false
	for i := 0; i < 50; i++ {
		resp, err := http.Get("http://" + addr + "/healthz")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				up = true
				break
			}
		}
		lastErr = err
		select {
		case runErr := <-errCh:
			t.Fatalf("run() exited early with: %v", runErr)
		case <-time.After(100 * time.Millisecond):
		}
	}
	if !up {
		t.Fatalf("collector never became healthy: %v", lastErr)
	}

	cancel()
	select {
	case err := <-errCh:
		if err != nil {
			t.Errorf("run() returned an error after graceful shutdown: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("run() did not return within 5s of its context being cancelled")
	}
}
