package indexer

import (
	"bytes"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// errOnWriteRecorder is an http.ResponseWriter whose Write always fails,
// so ServeHTTP's write-error branch (the one that logs through slog) can
// be driven without a real broken connection. Header and WriteHeader
// behave normally; only the body write fails, which is what a client
// disconnecting mid-response looks like to the handler.
type errOnWriteRecorder struct {
	header http.Header
	status int
}

func (w *errOnWriteRecorder) Header() http.Header {
	if w.header == nil {
		w.header = make(http.Header)
	}
	return w.header
}

func (w *errOnWriteRecorder) Write([]byte) (int, error) {
	return 0, errors.New("connection reset by peer")
}

func (w *errOnWriteRecorder) WriteHeader(statusCode int) { w.status = statusCode }

// TestMetricsServeHTTP_Branches drives every branch of
// (*Metrics).ServeHTTP: a snapshot with no successful tick (only the two
// always-present counters render), a successful tick without a cursor
// advance (the seconds-since-last-successful gauge appears, the cursor
// gauges do not), a successful tick with a cursor advance (all gauges
// appear), and a ResponseWriter whose first write fails (the handler logs
// the error through slog and emits nothing further). The handler needs
// only the Ingestor's in-memory status, so no Postgres is required — the
// Ingestor is constructed directly and its status driven through
// recordTick, exactly as Tick does in production.
func TestMetricsServeHTTP_Branches(t *testing.T) {
	const (
		failuresLine   = "tallybook_indexer_tick_failures_total"
		consecutiveLn  = "tallybook_indexer_consecutive_tick_failures"
		sinceTickLine  = "tallybook_indexer_seconds_since_last_successful_tick"
		cursorAgeLine  = "tallybook_indexer_seconds_since_cursor_advanced"
		cursorLedgerLn = "tallybook_indexer_cursor_ledger"
	)

	tests := []struct {
		name        string
		drive       func(ix *Ingestor)
		wantPresent []string
		wantAbsent  []string
	}{
		{
			name:        "no successful tick renders only the counters",
			drive:       func(ix *Ingestor) { ix.status.recordTick(errors.New("rpc down"), false, 0) },
			wantPresent: []string{failuresLine + " 1", consecutiveLn + " 1"},
			wantAbsent:  []string{sinceTickLine, cursorAgeLine, cursorLedgerLn},
		},
		{
			name:        "successful tick without a cursor advance adds the liveness gauge only",
			drive:       func(ix *Ingestor) { ix.status.recordTick(nil, false, 0) },
			wantPresent: []string{failuresLine + " 0", consecutiveLn + " 0", sinceTickLine},
			wantAbsent:  []string{cursorAgeLine, cursorLedgerLn},
		},
		{
			name:        "successful tick with a cursor advance adds every gauge",
			drive:       func(ix *Ingestor) { ix.status.recordTick(nil, true, 4590123) },
			wantPresent: []string{sinceTickLine, cursorAgeLine, cursorLedgerLn + " 4590123"},
			wantAbsent:  nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ix := &Ingestor{}
			tt.drive(ix)

			rec := httptest.NewRecorder()
			NewMetrics(ix).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
			}
			if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
				t.Errorf("Content-Type = %q, want a text/plain variant", ct)
			}
			body := rec.Body.String()
			for _, want := range tt.wantPresent {
				if !strings.Contains(body, want) {
					t.Errorf("body missing %q:\n%s", want, body)
				}
			}
			for _, absent := range tt.wantAbsent {
				if strings.Contains(body, absent) {
					t.Errorf("body unexpectedly contains %q:\n%s", absent, body)
				}
			}
		})
	}

	t.Run("a failing writer is logged and not fatal", func(t *testing.T) {
		var logged bytes.Buffer
		prev := slog.Default()
		slog.SetDefault(slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug})))
		t.Cleanup(func() { slog.SetDefault(prev) })

		ix := &Ingestor{}
		ix.status.recordTick(nil, true, 7) // all three blocks would write, but the first fails

		rw := &errOnWriteRecorder{}
		// Must not panic; the handler swallows the write error after logging it.
		NewMetrics(ix).ServeHTTP(rw, httptest.NewRequest(http.MethodGet, "/metrics", nil))

		if got := rw.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/plain") {
			t.Errorf("Content-Type = %q, want a text/plain variant", got)
		}
		if out := logged.String(); !strings.Contains(out, "metrics: write response") {
			t.Errorf("expected the write failure to be logged, got:\n%s", out)
		}
	})
}
