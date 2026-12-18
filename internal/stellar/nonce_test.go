package stellar

import (
	"bytes"
	"crypto/rand"
	"errors"
	"io"
	"testing"
	"testing/iotest"
)

func TestRandomNonce(t *testing.T) {
	errEntropy := errors.New("entropy source failed")

	tests := []struct {
		name    string
		reader  io.Reader
		want    int64
		wantErr error
	}{
		{name: "big endian bytes", reader: bytes.NewReader([]byte{0, 0, 0, 0, 0, 0, 1, 2}), want: 258},
		{name: "high bit set is negative", reader: bytes.NewReader([]byte{255, 255, 255, 255, 255, 255, 255, 255}), want: -1},
		{name: "reader error", reader: iotest.ErrReader(errEntropy), wantErr: errEntropy},
		{name: "short read", reader: bytes.NewReader([]byte{1, 2, 3}), wantErr: io.ErrUnexpectedEOF},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			previous := rand.Reader
			rand.Reader = tt.reader
			t.Cleanup(func() { rand.Reader = previous })

			got, err := randomNonce()
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("randomNonce() error = %v, want %v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("randomNonce() = %d, want %d", got, tt.want)
			}
		})
	}
}
