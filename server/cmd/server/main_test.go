package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// The app sits behind two proxies (edge, then the app's own Caddy), so the
// limiter must bucket by the client IP at X-Forwarded-For index 1 from
// behind — never by the shared proxy address.
func TestRateLimiterUsesClientIPBehindTwoProxies(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	})
	h := newRateLimiter(1, 1, 1)(ok)

	do := func(xff string) int {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set("X-Forwarded-For", xff)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}

	if code := do("1.1.1.1, 10.0.0.9"); code != http.StatusTeapot {
		t.Fatalf("first request: got %d, want 418", code)
	}
	if code := do("1.1.1.1, 10.0.0.9"); code != http.StatusTooManyRequests {
		t.Fatalf("repeat client: got %d, want 429", code)
	}
	if code := do("2.2.2.2, 10.0.0.9"); code != http.StatusTeapot {
		t.Errorf("second client behind same proxy: got %d, want 418 (shared bucket?)", code)
	}
}

func TestRateLimiterSingleForwardedEntry(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	})
	h := newRateLimiter(1, 1, 1)(ok)

	do := func() int {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set("X-Forwarded-For", "3.3.3.3")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}

	if code := do(); code != http.StatusTeapot {
		t.Fatalf("first request: got %d, want 418", code)
	}
	if code := do(); code != http.StatusTooManyRequests {
		t.Fatalf("repeat request: got %d, want 429", code)
	}
}
