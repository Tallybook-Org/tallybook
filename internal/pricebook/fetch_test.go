package pricebook

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// errorTransport is an http.RoundTripper that always returns a fixed error,
// exercising the branch where client.Do itself fails (network-level failure,
// distinct from a non-200 HTTP status).
type errorTransport struct{ err error }

func (t *errorTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, t.err
}

// errorBodyTransport returns a 200 response whose body returns an error on
// the first Read, exercising the io.ReadAll error branch.
type errorBodyTransport struct{}

func (t *errorBodyTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     make(http.Header),
		Body:       io.NopCloser(&errorReader{}),
	}, nil
}

type errorReader struct{}

func (r *errorReader) Read([]byte) (int, error) {
	return 0, errors.New("simulated read failure")
}

func TestHTTPFetcher_Fetch_ParseURIError(t *testing.T) {
	// A null byte triggers url.Parse to return "invalid control character in
	// URL", exercising the url.Parse error branch.
	fetcher := NewHTTPFetcher(&http.Client{})
	_, err := fetcher.Fetch(context.Background(), "http://example.com/\x00path")
	if err == nil {
		t.Fatal("Fetch returned nil error for URI containing a null byte, want parse error")
	}
	if !strings.Contains(err.Error(), "pricebook: parse schedule URI") {
		t.Errorf("error = %v, want it to contain 'pricebook: parse schedule URI'", err)
	}
}

func TestHTTPFetcher_Fetch_DefaultsForNilClientAndZeroMaxBytes(t *testing.T) {
	// An HTTPFetcher with both Client and MaxBytes at their zero values must
	// still work: nil Client is replaced by http.DefaultClient and zero
	// MaxBytes is replaced by DefaultMaxScheduleBytes.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	// Replace http.DefaultClient so the nil-client path talks to our test
	// server instead of the internet.
	orig := http.DefaultClient
	http.DefaultClient = srv.Client()
	t.Cleanup(func() { http.DefaultClient = orig })

	fetcher := &HTTPFetcher{} // Client == nil, MaxBytes == 0
	body, err := fetcher.Fetch(context.Background(), srv.URL+"/schedule.json")
	if err != nil {
		t.Fatalf("Fetch returned unexpected error: %v", err)
	}
	if string(body) != "ok" {
		t.Errorf("body = %q, want %q", string(body), "ok")
	}
}

func TestHTTPFetcher_Fetch_NetworkError(t *testing.T) {
	fetcher := &HTTPFetcher{Client: &http.Client{Transport: &errorTransport{err: errors.New("connection refused")}}}
	_, err := fetcher.Fetch(context.Background(), "http://example.com/schedule.json")
	if err == nil {
		t.Fatal("Fetch returned nil error for a transport that always fails, want network error")
	}
	if !strings.Contains(err.Error(), "pricebook: fetch schedule") {
		t.Errorf("error = %v, want it to contain 'pricebook: fetch schedule'", err)
	}
}

func TestHTTPFetcher_Fetch_ReadError(t *testing.T) {
	// The transport returns a 200 response whose body errors on Read,
	// exercising the io.ReadAll error branch.
	fetcher := &HTTPFetcher{Client: &http.Client{Transport: &errorBodyTransport{}}}
	_, err := fetcher.Fetch(context.Background(), "http://example.com/schedule.json")
	if err == nil {
		t.Fatal("Fetch returned nil error when body read fails, want read error")
	}
	if !strings.Contains(err.Error(), "pricebook: read schedule") {
		t.Errorf("error = %v, want it to contain 'pricebook: read schedule'", err)
	}
}

func TestHTTPFetcher_Fetch_AllErrorBranches(t *testing.T) {
	// A large server for the "body too large" case.
	largeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(make([]byte, 20))
	}))
	defer largeSrv.Close()

	tests := []struct {
		name    string
		fetcher *HTTPFetcher
		uri     string
		wantErr string
	}{
		{
			name:    "null byte in URI fails url.Parse",
			fetcher: NewHTTPFetcher(&http.Client{}),
			uri:     "http://example.com/\x00",
			wantErr: "pricebook: parse schedule URI",
		},
		{
			name:    "transport-level failure",
			fetcher: &HTTPFetcher{Client: &http.Client{Transport: &errorTransport{err: errors.New("refused")}}},
			uri:     "http://example.com/sched.json",
			wantErr: "pricebook: fetch schedule",
		},
		{
			name:    "body read failure",
			fetcher: &HTTPFetcher{Client: &http.Client{Transport: &errorBodyTransport{}}},
			uri:     "http://example.com/sched.json",
			wantErr: "pricebook: read schedule",
		},
		{
			name:    "body too large",
			fetcher: &HTTPFetcher{Client: largeSrv.Client(), MaxBytes: 5},
			uri:     largeSrv.URL + "/large",
			wantErr: "byte limit",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := tt.fetcher.Fetch(context.Background(), tt.uri)
			if err == nil {
				t.Fatalf("Fetch(%q) returned nil error, want error containing %q", tt.uri, tt.wantErr)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("error = %v, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}
