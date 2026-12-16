package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/IvanNas-cmd/bookfinder-by/internal/domain"
)

type stubPinger struct{ err error }

func (s stubPinger) Ping(context.Context) error { return s.err }

type stubMetrics struct{ snap MetricsSnapshot }

func (s stubMetrics) Metrics() MetricsSnapshot { return s.snap }

type stubSearcher struct {
	res domain.SearchResult
	err error
}

func (s stubSearcher) Search(context.Context, string) (domain.SearchResult, error) {
	return s.res, s.err
}

func TestHealthzMetricsAndSearchAPI(t *testing.T) {
	mux := NewMux(
		stubPinger{},
		stubMetrics{snap: MetricsSnapshot{SearchesTotal: 10, CacheHitsTotal: 6, CacheMissesTotal: 4, ProviderErrorsTotal: 1}},
		stubSearcher{res: domain.SearchResult{
			Query: "Harry Potter",
			Offers: []domain.BookOffer{
				{
					Source:   "officeton",
					Title:    "Harry Potter 1",
					Language: domain.LangEN,
					PriceBYN: "46.45",
					Stores: []domain.StoreStock{
						{City: "Минск", Address: "г. Минск, пр. Победителей, 9", InStock: true},
						{City: "Брест", Address: "г. Брест", InStock: true},
					},
				},
				{
					Source:   "belkniga",
					Title:    "Гарри Поттер",
					Language: domain.LangRU,
					PriceBYN: "30.00",
				},
			},
		}},
	)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "BookFinder BY") {
		t.Fatalf("expected 200 HTML console, got code=%d", rec.Code)
	}

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/search?q=Harry+Potter&lang=en&city=minsk", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 JSON from /api/search, got %d (%s)", rec.Code, rec.Body.String())
	}
	var got apiSearchResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("unmarshal /api/search: %v", err)
	}
	if len(got.Offers) != 1 || got.Offers[0].Language != domain.LangEN || len(got.Offers[0].Stores) != 1 {
		t.Fatalf("unexpected filtered API response: %+v", got)
	}

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", rec.Code)
	}

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "bookfinder_cache_hits_total 6") {
		t.Fatalf("unexpected metrics response: code=%d body=%s", rec.Code, rec.Body.String())
	}

	badMux := NewMux(stubPinger{err: errors.New("connection refused")}, nil, nil)
	rec = httptest.NewRecorder()
	badMux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 Service Unavailable, got %d", rec.Code)
	}
}
