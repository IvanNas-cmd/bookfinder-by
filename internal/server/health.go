package server

import (
	"context"
	"fmt"
	"net/http"
	"time"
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

// NewMux builds an HTTP handler serving /healthz and Prometheus-compatible /metrics.
func NewMux(pinger Pinger, metrics MetricsProvider) *http.ServeMux {
	mux := http.NewServeMux()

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
