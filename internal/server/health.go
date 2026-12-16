package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/IvanNas-cmd/bookfinder-by/internal/domain"
)

// Pinger checks database or upstream liveness.
type Pinger interface {
	Ping(ctx context.Context) error
}

// MetricsSnapshot holds point-in-time service counters exposed on /metrics.
type MetricsSnapshot struct {
	SearchesTotal       int64
	CacheHitsTotal      int64
	CacheMissesTotal    int64
	ProviderErrorsTotal int64
}

// MetricsProvider returns current service counters.
type MetricsProvider interface {
	Metrics() MetricsSnapshot
}

// SearchService executes book queries across configured store and digital providers.
type SearchService interface {
	Search(ctx context.Context, query string) (domain.SearchResult, error)
}

type apiSearchResponse struct {
	domain.SearchResult
	ElapsedMS int64  `json:"elapsed_ms"`
	City      string `json:"city"`
	Lang      string `json:"lang"`
}

// NewMux builds an HTTP handler serving /, /api/search, /healthz, and Prometheus-compatible /metrics.
func NewMux(pinger Pinger, metrics MetricsProvider, searcher SearchService) *http.ServeMux {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(testConsoleHTML))
	})

	mux.HandleFunc("GET /api/search", func(w http.ResponseWriter, r *http.Request) {
		if searcher == nil {
			http.Error(w, "search service unavailable", http.StatusServiceUnavailable)
			return
		}
		q := strings.TrimSpace(r.URL.Query().Get("q"))
		if len([]rune(q)) < 2 || len([]rune(q)) > 120 {
			http.Error(w, "query parameter q must be 2..120 characters", http.StatusBadRequest)
			return
		}
		lang := r.URL.Query().Get("lang")
		if lang != domain.LangEN {
			lang = domain.LangAll
		}
		city := r.URL.Query().Get("city")
		if city != domain.CityBelarus {
			city = domain.CityMinsk
		}

		start := time.Now()
		res, err := searcher.Search(r.Context(), q)
		if err != nil {
			http.Error(w, "search error: "+err.Error(), http.StatusBadGateway)
			return
		}

		filtered := filterForAPI(res, city, lang)
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(apiSearchResponse{
			SearchResult: filtered,
			ElapsedMS:    time.Since(start).Milliseconds(),
			City:         city,
			Lang:         lang,
		})
	})

	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if pinger != nil {
			if err := pinger.Ping(ctx); err != nil {
				http.Error(w, "db unhealthy: "+err.Error(), http.StatusServiceUnavailable)
				return
			}
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok\n"))
	})

	mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, _ *http.Request) {
		var m MetricsSnapshot
		if metrics != nil {
			m = metrics.Metrics()
		}
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		fmt.Fprintf(w, "# TYPE bookfinder_searches_total counter\nbookfinder_searches_total %d\n", m.SearchesTotal)
		fmt.Fprintf(w, "# TYPE bookfinder_cache_hits_total counter\nbookfinder_cache_hits_total %d\n", m.CacheHitsTotal)
		fmt.Fprintf(w, "# TYPE bookfinder_cache_misses_total counter\nbookfinder_cache_misses_total %d\n", m.CacheMissesTotal)
		fmt.Fprintf(w, "# TYPE bookfinder_provider_errors_total counter\nbookfinder_provider_errors_total %d\n", m.ProviderErrorsTotal)
	})

	return mux
}

func filterForAPI(res domain.SearchResult, city, lang string) domain.SearchResult {
	out := res
	out.Offers = nil
	for _, o := range res.Offers {
		if lang == domain.LangEN && !o.IsOriginalEnglish() {
			continue
		}
		var stores []domain.StoreStock
		for _, st := range o.Stores {
			if !st.InStock {
				continue
			}
			if city == domain.CityMinsk && !st.IsMinsk() {
				continue
			}
			stores = append(stores, st)
		}
		o.Stores = stores
		out.Offers = append(out.Offers, o)
	}
	if lang == domain.LangEN {
		out.Digital = nil
		for _, d := range res.Digital {
			if strings.Contains(strings.ToLower(d.Language), "en") {
				out.Digital = append(out.Digital, d)
			}
		}
	}
	return out
}
