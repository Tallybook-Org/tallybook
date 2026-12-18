package pricebook

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"testing"
	"time"
)

func TestSource_Stale(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	const ttl = time.Minute
	source := &Source{ttl: ttl, now: func() time.Time { return now }}

	tests := []struct {
		name      string
		fetchedAt int64
		want      bool
	}{
		{name: "never fetched", fetchedAt: 0, want: true},
		{name: "just fetched", fetchedAt: now.UnixNano(), want: false},
		{name: "just inside ttl", fetchedAt: now.Add(-ttl + time.Nanosecond).UnixNano(), want: false},
		{name: "exactly ttl old", fetchedAt: now.Add(-ttl).UnixNano(), want: true},
		{name: "older than ttl", fetchedAt: now.Add(-2 * ttl).UnixNano(), want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			entry := &operatorEntry{}
			entry.fetchedAt.Store(tt.fetchedAt)
			if got := source.stale(entry); got != tt.want {
				t.Errorf("stale() = %v, want %v", got, tt.want)
			}
		})
	}
}

// errorRecorder is a slog.Handler that keeps the "error" attribute of each
// record, so a test can assert what a background goroutine logged.
type errorRecorder struct {
	mu   sync.Mutex
	errs []error
}

func (r *errorRecorder) Enabled(context.Context, slog.Level) bool { return true }
func (r *errorRecorder) WithAttrs([]slog.Attr) slog.Handler       { return r }
func (r *errorRecorder) WithGroup(string) slog.Handler            { return r }

func (r *errorRecorder) Handle(_ context.Context, record slog.Record) error {
	record.Attrs(func(a slog.Attr) bool {
		if err, ok := a.Value.Any().(error); ok && a.Key == "error" {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.errs = append(r.errs, err)
		}
		return true
	})
	return nil
}

func (r *errorRecorder) recorded() []error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]error(nil), r.errs...)
}

func TestSource_RefreshInBackground(t *testing.T) {
	errChain := errors.New("chain unreachable")

	tests := []struct {
		name            string
		alreadyInFlight bool
		latestErr       error
		wantLatestCalls int
		wantErr         error
	}{
		{name: "skips when a refresh is in flight", alreadyInFlight: true},
		{name: "logs a failed chain read", latestErr: errChain, wantLatestCalls: 1, wantErr: errChain},
		{name: "logs an operator with no versions", wantLatestCalls: 1, wantErr: ErrNoVersions},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			recorder := &errorRecorder{}
			previous := slog.Default()
			slog.SetDefault(slog.New(recorder))
			t.Cleanup(func() { slog.SetDefault(previous) })

			book := newFakeBook()
			book.latestErr = tt.latestErr
			source, err := NewSource(Config{
				Book:  book,
				Fetch: func(context.Context, string) ([]byte, error) { return nil, nil },
			})
			if err != nil {
				t.Fatalf("NewSource returned unexpected error: %v", err)
			}
			entry := source.entryFor(testOperator)
			entry.refreshing.Store(tt.alreadyInFlight)

			source.refreshInBackground(context.Background(), testOperator, entry)

			if !tt.alreadyInFlight {
				deadline := time.Now().Add(5 * time.Second)
				for entry.refreshing.Load() {
					if time.Now().After(deadline) {
						t.Fatal("background refresh did not finish")
					}
					time.Sleep(time.Millisecond)
				}
			}

			if got, _ := book.counts(); got != tt.wantLatestCalls {
				t.Errorf("Latest calls = %d, want %d", got, tt.wantLatestCalls)
			}
			if got := entry.refreshing.Load(); got != tt.alreadyInFlight {
				t.Errorf("refreshing = %v, want %v", got, tt.alreadyInFlight)
			}
			logged := recorder.recorded()
			if tt.wantErr == nil {
				if len(logged) != 0 {
					t.Errorf("logged errors = %v, want none", logged)
				}
				return
			}
			if len(logged) != 1 || !errors.Is(logged[0], tt.wantErr) {
				t.Errorf("logged errors = %v, want one matching %v", logged, tt.wantErr)
			}
		})
	}
}
