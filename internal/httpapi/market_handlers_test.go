package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"clawbench-fleet/internal/config"
)

func TestMarketPublicGuard(t *testing.T) {
	ok := func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }

	// No token: only loopback clients pass.
	s := &Server{cfg: config.Config{}}
	h := s.marketPublic(ok)
	for _, tc := range []struct {
		remote string
		want   int
	}{
		{"127.0.0.1:1234", http.StatusNoContent},
		{"[::1]:1234", http.StatusNoContent},
		{"10.0.0.9:1234", http.StatusForbidden},
		{"bad", http.StatusForbidden},
	} {
		req := httptest.NewRequest(http.MethodGet, "/market/apps/index.json", http.NoBody)
		req.RemoteAddr = tc.remote
		rec := httptest.NewRecorder()
		h(rec, req)
		if rec.Code != tc.want {
			t.Fatalf("remote %q = %d, want %d", tc.remote, rec.Code, tc.want)
		}
	}

	// With a token: the bearer header is required, even from loopback.
	s = &Server{cfg: config.Config{Market: config.MarketConfig{Token: "tok"}}}
	h = s.marketPublic(ok)
	for _, tc := range []struct {
		auth string
		want int
	}{
		{"", http.StatusUnauthorized},
		{"Bearer wrong", http.StatusUnauthorized},
		{"Bearer tok", http.StatusNoContent},
	} {
		req := httptest.NewRequest(http.MethodGet, "/market/apps/index.json", http.NoBody)
		req.RemoteAddr = "127.0.0.1:1234"
		req.Header.Set("Authorization", tc.auth)
		rec := httptest.NewRecorder()
		h(rec, req)
		if rec.Code != tc.want {
			t.Fatalf("auth %q = %d, want %d", tc.auth, rec.Code, tc.want)
		}
	}
}
