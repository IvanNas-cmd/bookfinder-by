package service

import (
	"context"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/IvanNas-cmd/bookfinder-by/internal/domain"
	"github.com/IvanNas-cmd/bookfinder-by/internal/server"
)

// StoreProvider searches physical Belarusian bookstores.
type StoreProvider interface {
	Name() string
	Search(ctx context.Context, query string) ([]domain.BookOffer, error)
}

// DigitalProvider searches open/legal digital libraries for PDF/EPUB/online editions.
type DigitalProvider interface {
	Name() string
	Search(ctx context.Context, query string) ([]domain.DigitalBook, error)
}

// CacheRepository caches aggregated search results.
type CacheRepository interface {
	GetCachedSearch(ctx context.Context, query string) (domain.SearchResult, bool, error)
	PutCachedSearch(ctx context.Context, query string, res domain.SearchResult, ttl time.Duration) error
}

// Finder coordinates concurrent fan-out search across all book providers with caching.
type Finder struct {
	stores   []StoreProvider
	digitals []DigitalProvider
	cache    CacheRepository
	timeout  time.Duration
	cacheTTL time.Duration
	logger   *slog.Logger

	searchesTotal       atomic.Int64
	cacheHitsTotal      atomic.Int64
	cacheMissesTotal    atomic.Int64
	providerErrorsTotal atomic.Int64
}

// Metrics returns atomic search and cache counters for /metrics.
func (f *Finder) Metrics() server.MetricsSnapshot {
	return server.MetricsSnapshot{
		SearchesTotal:       f.searchesTotal.Load(),
		CacheHitsTotal:      f.cacheHitsTotal.Load(),
		CacheMissesTotal:    f.cacheMissesTotal.Load(),
		ProviderErrorsTotal: f.providerErrorsTotal.Load(),
	}
}

// NewFinder constructs a Finder service.
func NewFinder(
	stores []StoreProvider,
	digitals []DigitalProvider,
	cache CacheRepository,
	timeout time.Duration,
	cacheTTL time.Duration,
	logger *slog.Logger,
) *Finder {
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	if cacheTTL <= 0 {
		cacheTTL = 30 * time.Minute
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Finder{
		stores:   stores,
		digitals: digitals,
		cache:    cache,
		timeout:  timeout,
		cacheTTL: cacheTTL,
		logger:   logger,
	}
}

// Search queries cache first, then fans out concurrently across all providers.
// Partial provider failures are recorded in FailedSources without aborting the response.
func (f *Finder) Search(ctx context.Context, rawQuery string) (domain.SearchResult, error) {
	query := strings.TrimSpace(rawQuery)
	if query == "" {
		return domain.SearchResult{}, nil
	}
	f.searchesTotal.Add(1)

	if f.cache != nil {
		if cached, ok, err := f.cache.GetCachedSearch(ctx, query); err == nil && ok {
			f.cacheHitsTotal.Add(1)
			return cached, nil
		}
	}
	f.cacheMissesTotal.Add(1)

	searchCtx, cancel := context.WithTimeout(ctx, f.timeout)
	defer cancel()

	var (
		mu      sync.Mutex
		wg      sync.WaitGroup
		offers  []domain.BookOffer
		digital []domain.DigitalBook
		failed  []string
	)

	for _, sp := range f.stores {
		wg.Add(1)
		go func(p StoreProvider) {
			defer wg.Done()
			items, err := p.Search(searchCtx, query)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				f.providerErrorsTotal.Add(1)
				f.logger.Warn("store provider failed", "provider", p.Name(), "err", err)
				failed = append(failed, p.Name())
				return
			}
			offers = append(offers, items...)
		}(sp)
	}

	for _, dp := range f.digitals {
		wg.Add(1)
		go func(p DigitalProvider) {
			defer wg.Done()
			items, err := p.Search(searchCtx, query)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				f.providerErrorsTotal.Add(1)
				f.logger.Warn("digital provider failed", "provider", p.Name(), "err", err)
				failed = append(failed, p.Name())
				return
			}
			digital = append(digital, items...)
		}(dp)
	}

	wg.Wait()

	// Prioritize Minsk stores inside each offer so Minsk addresses always come first.
	for i := range offers {
		sort.SliceStable(offers[i].Stores, func(a, b int) bool {
			return offers[i].Stores[a].IsMinsk() && !offers[i].Stores[b].IsMinsk()
		})
	}
	// Sort offers by query relevance first (matching words in title), then by store availability.
	queryWords := splitWords(query)
	sort.SliceStable(offers, func(a, b int) bool {
		sa := titleMatchScore(offers[a].Title, queryWords)
		sb := titleMatchScore(offers[b].Title, queryWords)
		if sa != sb {
			return sa > sb
		}
		return len(offers[a].Stores) > len(offers[b].Stores)
	})

	digital = deduplicateDigital(digital)
	sort.Strings(failed)

	res := domain.SearchResult{
		Query:         query,
		Offers:        offers,
		Digital:       digital,
		FailedSources: failed,
	}

	// Only cache when we got at least some data and not everything failed.
	if f.cache != nil && (len(res.Offers) > 0 || len(res.Digital) > 0) {
		if err := f.cache.PutCachedSearch(ctx, query, res, f.cacheTTL); err != nil {
			f.logger.Warn("failed to cache search result", "query", query, "err", err)
		}
	}

	return res, nil
}

func deduplicateDigital(in []domain.DigitalBook) []domain.DigitalBook {
	seen := make(map[string]struct{}, len(in))
	out := make([]domain.DigitalBook, 0, len(in))
	for _, b := range in {
		key := b.ReaderURL
		if key == "" {
			key = b.PDFURL + "|" + b.EPUBURL
		}
		if key == "" {
			continue
		}
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, b)
	}
	return out
}

func splitWords(s string) []string {
	raw := strings.Fields(strings.ToLower(s))
	var out []string
	for _, w := range raw {
		w = strings.Trim(w, `.,!?:;«»"'()`)
		if len([]rune(w)) >= 3 {
			out = append(out, w)
		}
	}
	return out
}

func titleMatchScore(title string, queryWords []string) int {
	if len(queryWords) == 0 {
		return 0
	}
	low := strings.ToLower(title)
	score := 0
	for _, w := range queryWords {
		if strings.Contains(low, w) {
			score++
		}
	}
	return score
}
