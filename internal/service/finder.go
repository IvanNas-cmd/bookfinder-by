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

const (
	cacheOpTimeout           = 3 * time.Second
	degradedCacheTTL         = 2 * time.Minute
	defaultFallbackMinBudget = 4 * time.Second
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
	stores            []StoreProvider
	digitals          []DigitalProvider
	cache             CacheRepository
	timeout           time.Duration
	cacheTTL          time.Duration
	fallbackMinBudget time.Duration
	logger            *slog.Logger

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
		stores:            stores,
		digitals:          digitals,
		cache:             cache,
		timeout:           timeout,
		cacheTTL:          cacheTTL,
		fallbackMinBudget: defaultFallbackMinBudget,
		logger:            logger,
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
		cacheCtx, cacheCancel := context.WithTimeout(ctx, cacheOpTimeout)
		cached, ok, err := f.cache.GetCachedSearch(cacheCtx, query)
		cacheCancel()
		if err != nil {
			f.logger.Warn("cache lookup failed", "query", query, "err", err)
		} else if ok {
			f.cacheHitsTotal.Add(1)
			return cached, nil
		}
	}
	f.cacheMissesTotal.Add(1)

	searchCtx, cancel := context.WithTimeout(ctx, f.timeout)
	defer cancel()

	var (
		mu            sync.Mutex
		wg            sync.WaitGroup
		offers        []domain.BookOffer
		digital       []domain.DigitalBook
		failed        []string
		storeFailures int
	)

	wg.Add(1)
	go func() {
		defer wg.Done()
		stOffers, stFailed, stFailures := f.searchStores(searchCtx, query, true)
		mu.Lock()
		defer mu.Unlock()
		offers = append(offers, stOffers...)
		failed = append(failed, stFailed...)
		storeFailures = stFailures
	}()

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

	sortOfferStoresMinskFirst(offers)
	offers = filterAndSortOffers(query, offers, false)
	digital = filterAndSortDigital(query, deduplicateDigital(digital))

	// Budget-guarded fallback search if strict query yielded 0 bookstore offers.
	fallbackUsed := ""
	if len(offers) == 0 && len(f.stores) > 0 && storeFailures < len(f.stores) && searchCtx.Err() == nil {
		minBudget := f.fallbackMinBudget
		if minBudget <= 0 {
			minBudget = defaultFallbackMinBudget
		}
		deadline, hasDeadline := searchCtx.Deadline()
		if !hasDeadline || time.Until(deadline) >= minBudget {
			if fbQuery, matchWithFB := domain.BuildFallbackQuery(query); fbQuery != "" {
				fbRaw, _, _ := f.searchStores(searchCtx, fbQuery, false)
				sortOfferStoresMinskFirst(fbRaw)
				var fbFiltered []domain.BookOffer
				if matchWithFB {
					fbFiltered = filterAndSortOffers(fbQuery, fbRaw, false)
				} else {
					fbFiltered = filterAndSortOffers(query, fbRaw, true)
				}
				if len(fbFiltered) > 0 {
					offers = fbFiltered
					fallbackUsed = fbQuery
				}
			}
		}
	}

	sort.Strings(failed)

	res := domain.SearchResult{
		Query:         query,
		FallbackQuery: fallbackUsed,
		Offers:        offers,
		Digital:       digital,
		FailedSources: failed,
	}

	// Only cache when we got results and did not suffer a total physical store outage.
	allStoresFailed := len(f.stores) > 0 && storeFailures == len(f.stores) && len(res.Offers) == 0
	if f.cache != nil && (len(res.Offers) > 0 || len(res.Digital) > 0) && !allStoresFailed {
		ttl := f.cacheTTL
		if len(res.FailedSources) > 0 && ttl > degradedCacheTTL {
			ttl = degradedCacheTTL
		}
		putCtx, putCancel := context.WithTimeout(ctx, cacheOpTimeout)
		err := f.cache.PutCachedSearch(putCtx, query, res, ttl)
		putCancel()
		if err != nil {
			f.logger.Warn("failed to cache search result", "query", query, "err", err)
		}
	}

	return res, nil
}

func (f *Finder) searchStores(ctx context.Context, query string, recordErrors bool) ([]domain.BookOffer, []string, int) {
	var (
		mu            sync.Mutex
		wg            sync.WaitGroup
		offers        []domain.BookOffer
		failed        []string
		storeFailures int
	)
	for _, sp := range f.stores {
		wg.Add(1)
		go func(p StoreProvider) {
			defer wg.Done()
			items, err := p.Search(ctx, query)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				if recordErrors {
					f.providerErrorsTotal.Add(1)
					f.logger.Warn("store provider failed", "provider", p.Name(), "err", err)
				} else {
					f.logger.Debug("fallback store provider failed", "provider", p.Name(), "query", query, "err", err)
				}
				failed = append(failed, p.Name())
				storeFailures++
				return
			}
			offers = append(offers, items...)
		}(sp)
	}
	wg.Wait()
	return offers, failed, storeFailures
}

func sortOfferStoresMinskFirst(offers []domain.BookOffer) {
	for i := range offers {
		sort.SliceStable(offers[i].Stores, func(a, b int) bool {
			if offers[i].Stores[a].InStock != offers[i].Stores[b].InStock {
				return offers[i].Stores[a].InStock
			}
			return offers[i].Stores[a].IsMinsk() && !offers[i].Stores[b].IsMinsk()
		})
	}
}

func deduplicateDigital(in []domain.DigitalBook) []domain.DigitalBook {
	seenIdx := make(map[string]int, len(in))
	out := make([]domain.DigitalBook, 0, len(in))
	for _, b := range in {
		key := b.ReaderURL
		if key == "" {
			key = b.PDFURL + "|" + b.EPUBURL
		}
		if key == "" {
			continue
		}
		if idx, dup := seenIdx[key]; dup {
			if out[idx].PDFURL == "" && b.PDFURL != "" {
				out[idx].PDFURL = b.PDFURL
			}
			if out[idx].EPUBURL == "" && b.EPUBURL != "" {
				out[idx].EPUBURL = b.EPUBURL
			}
			if out[idx].CoverURL == "" && b.CoverURL != "" {
				out[idx].CoverURL = b.CoverURL
			}
			if out[idx].Author == "" && b.Author != "" {
				out[idx].Author = b.Author
			}
			continue
		}
		seenIdx[key] = len(out)
		out = append(out, b)
	}
	return out
}

func filterAndSortOffers(query string, in []domain.BookOffer, strict bool) []domain.BookOffer {
	seen := make(map[string]struct{}, len(in))
	type scored struct {
		offer domain.BookOffer
		score int
	}
	var kept []scored
	latinQuery := domain.QueryHasLatin(query)

	for _, o := range in {
		key := o.Source + "|" + o.URL
		if _, dup := seen[key]; dup && o.URL != "" {
			continue
		}
		m := domain.ComputeMatch(query, o.Title, o.Author)
		rel := m.IsRelevant()
		if strict {
			rel = m.IsRelevantStrict()
		}
		if !rel {
			continue
		}
		if o.URL != "" {
			seen[key] = struct{}{}
		}
		if o.Language == "" {
			o.Language = domain.DetectBookLanguage(o.Title, "")
		}
		score := m.Score()
		if o.MinskStoresCount() > 0 {
			score += 5
		}
		if latinQuery {
			switch o.Language {
			case domain.LangEN:
				score += 8
			case domain.LangBilingual:
				score += 2
			}
		}
		kept = append(kept, scored{offer: o, score: score})
	}

	sort.SliceStable(kept, func(i, j int) bool {
		if kept[i].score != kept[j].score {
			return kept[i].score > kept[j].score
		}
		return kept[i].offer.MinskStoresCount() > kept[j].offer.MinskStoresCount()
	})

	out := make([]domain.BookOffer, len(kept))
	for i := range kept {
		out[i] = kept[i].offer
	}
	return out
}

func filterAndSortDigital(query string, in []domain.DigitalBook) []domain.DigitalBook {
	type scored struct {
		book  domain.DigitalBook
		score int
	}
	var kept []scored
	for _, b := range in {
		m := domain.ComputeMatch(query, b.Title, b.Author)
		if !m.IsRelevantStrict() {
			continue
		}
		score := m.Score()
		if b.PDFURL != "" {
			score += 4
		}
		if b.EPUBURL != "" {
			score += 4
		}
		kept = append(kept, scored{book: b, score: score})
	}

	sort.SliceStable(kept, func(i, j int) bool {
		return kept[i].score > kept[j].score
	})

	if len(kept) > 4 {
		kept = kept[:4]
	}
	out := make([]domain.DigitalBook, len(kept))
	for i := range kept {
		out[i] = kept[i].book
	}
	return out
}
