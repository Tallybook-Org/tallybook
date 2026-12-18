package settle

import (
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestMetrics_LastChainReadSecondsValueAndError(t *testing.T) {
	tests := []struct {
		name    string
		readAgo time.Duration
		read    bool
		wantErr string
	}{
		{name: "no successful read yet", wantErr: "no successful chain read recorded yet"},
		{name: "reports seconds since the last read", read: true, readAgo: 90 * time.Second},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			daemon := &Daemon{}
			if tt.read {
				daemon.chainRead.recordSuccess(time.Now().Add(-tt.readAgo))
			}
			metrics := &Metrics{daemon: daemon}

			got, err := metrics.lastChainReadSeconds()
			if tt.wantErr != "" {
				// The package defines no sentinel for this, so match the text.
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("lastChainReadSeconds() error = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("lastChainReadSeconds() returned unexpected error: %v", err)
			}
			seconds, err := strconv.Atoi(got)
			if err != nil {
				t.Fatalf("lastChainReadSeconds() = %q, want an integer: %v", got, err)
			}
			if seconds < 90 || seconds > 100 {
				t.Errorf("lastChainReadSeconds() = %d, want about 90", seconds)
			}
		})
	}
}
