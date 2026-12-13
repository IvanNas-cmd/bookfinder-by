package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type stubPinger struct{ err error }

func (s stubPinger) Ping(context.Context) error { return s.err }

type stubMetrics struct{ snap MetricsSnapshot }

func (s stubMetrics) Metrics() MetricsSnapshot { return s.snap }

func TestHealthzAndMetrics(t *testing.T) {
	mux := NewMux(
		stubPinger{},
		stubMetrics{snap: MetricsSnapshot{SearchesTotal: 10, CacheHitsTotal: 6, CacheMissesTotal: 4, ProviderErrorsTotal: 1}},
	)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", rec.Code)
	}

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "bookfinder_cache_hits_total 6") {
		t.Fatalf("unexpected metrics response: code=%d body=%s", rec.Code, rec.Body.String())
	}

	// Unhealthy DB should return 503.
	badMux := NewMux(stubPinger{err: errors.New("connection refused")}, nil)
	rec = httptest.NewRecorder()
	badMux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 Service Unavailable, got %d", rec.Code)
	}
}
