package settle

import (
	"context"
	"testing"
	"time"
)

// TestRetryOptions_resolved_FillsZeroValues verifies that resolved() substitutes
// sensible defaults for every zero or nil field. The existing SubmitWithRetry
// tests always pass fully-populated options (non-zero delays, non-nil hooks), so
// none of resolved()'s six default-substitution branches were reached.
func TestRetryOptions_resolved_FillsZeroValues(t *testing.T) {
	zero := RetryOptions{} // all fields at their zero values
	got := zero.resolved()

	tests := []struct {
		name    string
		check   func() bool
		wantMsg string
	}{
		{
			name:    "InitialDelay <= 0 defaults to 1s",
			check:   func() bool { return got.InitialDelay == time.Second },
			wantMsg: "InitialDelay should be 1s when the input is zero",
		},
		{
			name:    "MaxDelay <= 0 defaults to InitialDelay",
			check:   func() bool { return got.MaxDelay == got.InitialDelay },
			wantMsg: "MaxDelay should equal InitialDelay when the input is zero",
		},
		{
			name:    "Multiplier <= 1 defaults to 2",
			check:   func() bool { return got.Multiplier == 2 },
			wantMsg: "Multiplier should be 2 when the input is zero",
		},
		{
			name:    "nil Now is wired to a real clock",
			check:   func() bool { return got.Now != nil },
			wantMsg: "Now should not be nil after resolved()",
		},
		{
			name:    "nil Sleep is wired to realSleep",
			check:   func() bool { return got.Sleep != nil },
			wantMsg: "Sleep should not be nil after resolved()",
		},
		{
			name:    "nil Jitter is wired to defaultJitter",
			check:   func() bool { return got.Jitter != nil },
			wantMsg: "Jitter should not be nil after resolved()",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if !tt.check() {
				t.Error(tt.wantMsg)
			}
		})
	}
}

// TestRetryOptions_resolved_PreservesNonZeroValues verifies that resolved()
// does not overwrite fields the caller already set, covering the false
// branches of every if condition in resolved.
func TestRetryOptions_resolved_PreservesNonZeroValues(t *testing.T) {
	fixedNow := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	nowFn := func() time.Time { return fixedNow }
	sleepFn := func(_ context.Context, _ time.Duration) error { return nil }
	jitterFn := func(d time.Duration) time.Duration { return d }

	in := RetryOptions{
		InitialDelay:   5 * time.Second,
		MaxDelay:       10 * time.Minute,
		Multiplier:     3,
		TightenedDelay: 2 * time.Second,
		Now:            nowFn,
		Sleep:          sleepFn,
		Jitter:         jitterFn,
	}

	got := in.resolved()

	if got.InitialDelay != 5*time.Second {
		t.Errorf("InitialDelay = %v, want 5s — resolved() must not overwrite a caller-set value", got.InitialDelay)
	}
	if got.MaxDelay != 10*time.Minute {
		t.Errorf("MaxDelay = %v, want 10m — resolved() must not overwrite a caller-set value", got.MaxDelay)
	}
	if got.Multiplier != 3 {
		t.Errorf("Multiplier = %v, want 3 — resolved() must not overwrite a caller-set value", got.Multiplier)
	}
	if got.Now == nil {
		t.Error("Now is nil after resolved(), want caller-set value preserved")
	}
	if got.Sleep == nil {
		t.Error("Sleep is nil after resolved(), want caller-set value preserved")
	}
	if got.Jitter == nil {
		t.Error("Jitter is nil after resolved(), want caller-set value preserved")
	}
	// Confirm the Now function is the one we passed: its return value is deterministic.
	if got.Now() != fixedNow {
		t.Errorf("Now() = %v, want %v — resolved() must not replace a non-nil Now", got.Now(), fixedNow)
	}
}

// TestRetryOptions_resolved_MaxDelayDefaultsToInitialDelay covers the specific
// case where MaxDelay is zero but InitialDelay is non-zero: MaxDelay should be
// set to the already-resolved InitialDelay, not to 0 or some other value.
func TestRetryOptions_resolved_MaxDelayDefaultsToInitialDelay(t *testing.T) {
	in := RetryOptions{
		InitialDelay: 7 * time.Second,
		// MaxDelay left as zero
		Multiplier: 2,
	}
	got := in.resolved()

	if got.MaxDelay != 7*time.Second {
		t.Errorf("MaxDelay = %v, want 7s (== InitialDelay) when MaxDelay was zero and InitialDelay was non-zero",
			got.MaxDelay)
	}
}
