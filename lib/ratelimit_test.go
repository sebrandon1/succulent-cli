package lib

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func okStatusHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}
}

func TestRateLimitedTransportPacesRequests(t *testing.T) {
	server := httptest.NewServer(okStatusHandler())
	defer server.Close()

	client, err := NewClientWithOptions(server.URL, true, "", ClientOptions{
		RateLimit: 20,
		RateBurst: 1,
	})
	if err != nil {
		t.Fatalf("NewClientWithOptions() error = %v", err)
	}

	if client.RateLimiter == nil {
		t.Fatal("expected a rate limiter, got nil")
	}

	const requests = 5

	start := time.Now()

	for range requests {
		resp, err := client.getRaw(context.Background(), server.URL)
		if err != nil {
			t.Fatalf("getRaw() error = %v", err)
		}

		_ = resp.Body.Close()
	}

	// At 20 requests/second with a burst of 1, the four gaps after the first
	// request add up to about 200ms. Timing can only overshoot, so a lower
	// bound is safe to assert.
	if elapsed := time.Since(start); elapsed < 150*time.Millisecond {
		t.Fatalf("%d paced requests took %v, want at least 150ms", requests, elapsed)
	}
}

func TestRateLimiterDisabledByZeroRate(t *testing.T) {
	client := newTestClient("http://example.test")

	if client.RateLimiter != nil {
		t.Error("expected no rate limiter when RateLimit is zero")
	}
}

func TestRateLimiterUsesDefaultBurst(t *testing.T) {
	client, err := NewClientWithOptions("http://example.test", true, "", ClientOptions{RateLimit: 2})
	if err != nil {
		t.Fatalf("NewClientWithOptions() error = %v", err)
	}

	if got := client.RateLimiter.Burst(); got != DefaultRateBurst {
		t.Errorf("burst = %d, want %d", got, DefaultRateBurst)
	}
}

func TestRateLimitedTransportHonorsCanceledContext(t *testing.T) {
	server := httptest.NewServer(okStatusHandler())
	defer server.Close()

	client, err := NewClientWithOptions(server.URL, true, "", ClientOptions{
		RateLimit: 0.001,
		RateBurst: 1,
	})
	if err != nil {
		t.Fatalf("NewClientWithOptions() error = %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL, nil)
	if err != nil {
		t.Fatalf("NewRequestWithContext() error = %v", err)
	}

	start := time.Now()

	resp, err := client.HTTPClient.Do(req)
	if resp != nil {
		_ = resp.Body.Close()
	}

	if err == nil {
		t.Fatal("expected an error for a canceled context")
	}

	// Waiting for a token must give up with the context instead of blocking on
	// the (deliberately tiny) rate.
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("canceled request took %v; the limiter wait should abort at once", elapsed)
	}
}

func TestWithTimeoutSharesRateLimiter(t *testing.T) {
	client, err := NewClientWithOptions("http://example.test", true, "", ClientOptions{
		RateLimit: 5,
	})
	if err != nil {
		t.Fatalf("NewClientWithOptions() error = %v", err)
	}

	derived := client.WithTimeout(time.Second)
	if derived.RateLimiter != client.RateLimiter {
		t.Error("WithTimeout() should share the original rate limiter")
	}
}

func TestRetryOn429ThenSuccess(t *testing.T) {
	var attempts atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if attempts.Add(1) == 1 {
			// Retry-After: 0 keeps the test fast while still exercising the
			// header path; it overrides the local backoff.
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)

			return
		}

		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	defer server.Close()

	client := newTestClient(server.URL)

	resp, err := client.getRaw(context.Background(), server.URL+"/test")
	if err != nil {
		t.Fatalf("expected success after a 429 retry, got %v", err)
	}
	defer resp.Body.Close()

	if got := attempts.Load(); got != 2 {
		t.Errorf("expected 2 attempts, got %d", got)
	}
}

func TestRateLimitErrorAfterRetries(t *testing.T) {
	var attempts atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		attempts.Add(1)
		w.Header().Set("Retry-After", "0")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer server.Close()

	client := newTestClient(server.URL)

	resp, err := client.getRaw(context.Background(), server.URL+"/test")
	if resp != nil {
		defer resp.Body.Close()
	}

	if err == nil {
		t.Fatal("expected an error when every attempt is rate limited")
	}

	var rateErr *RateLimitError
	if !errors.As(err, &rateErr) {
		t.Fatalf("error = %v, want a *RateLimitError", err)
	}

	if got := attempts.Load(); got != int32(client.MaxRetries) {
		t.Errorf("expected %d attempts, got %d", client.MaxRetries, got)
	}

	// A rate-limited server is reachable, so the connectivity hint would
	// mislead the reader.
	if strings.Contains(err.Error(), "check --url and --verify-ssl settings") {
		t.Errorf("rate limit error carries the connectivity hint: %v", err)
	}
}

func TestRateLimitErrorReportsRetryAfter(t *testing.T) {
	tests := []struct {
		name     string
		after    time.Duration
		contains string
	}{
		{name: "with delay", after: 2 * time.Second, contains: "wait 2s"},
		{name: "without delay", after: 0, contains: "wait a moment"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if msg := (&RateLimitError{RetryAfter: tt.after}).Error(); !strings.Contains(msg, tt.contains) {
				t.Errorf("error message %q does not contain %q", msg, tt.contains)
			}
		})
	}
}
