package service

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IvanNas-cmd/bookfinder-by/internal/domain"
)

type stubStoreProvider struct {
	name   string
	offers []domain.BookOffer
	err    error
	delay  time.Duration
}

func (s stubStoreProvider) Name() string { return s.name }
func (s stubStoreProvider) Search(ctx context.Context, _ string) ([]domain.BookOffer, error) {
	if s.delay > 0 {
		select {
		case <-time.After(s.delay):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return s.offers, s.err
}

type stubDigitalProvider struct {
	name  string
	books []domain.DigitalBook
	err   error
}

func (s stubDigitalProvider) Name() string { return s.name }
func (s stubDigitalProvider) Search(_ context.Context, _ string) ([]domain.DigitalBook, error) {
	return s.books, s.err
}

type memCache struct {
	data     map[string]domain.SearchResult
	lastTTL  time.Duration
	putCount int
	getErr   error
}

func (m *memCache) GetCachedSearch(_ context.Context, q string) (domain.SearchResult, bool, error) {
	if m.getErr != nil {
		return domain.SearchResult{}, false, m.getErr
	}
	v, ok := m.data[q]
	if ok {
		v.FromCache = true
	}
	return v, ok, nil
}

func (m *memCache) PutCachedSearch(_ context.Context, q string, res domain.SearchResult, ttl time.Duration) error {
	m.putCount++
	m.lastTTL = ttl
	m.data[q] = res
	return nil
}

func TestFinder_FanOutGracefulDegradationAndCache(t *testing.T) {
	cache := &memCache{data: make(map[string]domain.SearchResult)}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	f := NewFinder(
		[]StoreProvider{
			stubStoreProvider{
				name: "belkniga",
				offers: []domain.BookOffer{{
					Source:   "belkniga",
					Title:    "Мастер и Маргарита",
					PriceBYN: "24.00",
					Stores: []domain.StoreStock{
						{StoreName: "Брест", City: "Брест", Address: "г. Брест"},
						{StoreName: "Светоч", City: "Минск", Address: "г. Минск, пр-т Победителей, 11"},
					},
				}},
			},
			stubStoreProvider{name: "bukvaeshka", err: errors.New("upstream 503")},
		},
		[]DigitalProvider{
			stubDigitalProvider{
				name: "archive.org",
				books: []domain.DigitalBook{
					{Source: "archive.org", Title: "Мастер и Маргарита", PDFURL: "https://archive.org/1.pdf", ReaderURL: "https://archive.org/details/1"},
				},
			},
		},
		cache,
		2*time.Second,
		5*time.Minute,
		logger,
	)

	res, err := f.Search(context.Background(), "Мастер и Маргарита")
	if err != nil {
		t.Fatalf("Search err: %v", err)
	}
	if res.FromCache {
		t.Fatalf("expected live search, got FromCache=true")
	}
	if len(res.Offers) != 1 || len(res.Digital) != 1 {
		t.Fatalf("unexpected counts: offers=%d digital=%d", len(res.Offers), len(res.Digital))
	}
	if res.Offers[0].Stores[0].City != "Минск" {
		t.Fatalf("expected Minsk store sorted first, got %+v", res.Offers[0].Stores)
	}
	if len(res.FailedSources) != 1 || res.FailedSources[0] != "bukvaeshka" {
		t.Fatalf("expected failed source bukvaeshka, got %v", res.FailedSources)
	}

	// Second call should hit cache.
	res2, err := f.Search(context.Background(), "Мастер и Маргарита")
	if err != nil || !res2.FromCache {
		t.Fatalf("expected cache hit on second call, fromCache=%v err=%v", res2.FromCache, err)
	}
}

func TestFinder_TimeoutCancelsSlowProvider(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	f := NewFinder(
		[]StoreProvider{
			stubStoreProvider{name: "slow_store", delay: 500 * time.Millisecond},
		},
		nil,
		nil,
		40*time.Millisecond,
		time.Minute,
		logger,
	)

	res, err := f.Search(context.Background(), "Go Programming")
	if err != nil {
		t.Fatalf("Search err: %v", err)
	}
	if len(res.FailedSources) != 1 || res.FailedSources[0] != "slow_store" {
		t.Fatalf("expected slow_store timeout recorded in FailedSources, got %v", res.FailedSources)
	}
}

func TestFinder_RelevanceFilteringSortingAndMetrics(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	f := NewFinder(
		[]StoreProvider{
			stubStoreProvider{
				name: "belkniga",
				offers: []domain.BookOffer{
					{Source: "belkniga", Title: "Белые ночи", URL: "https://b/1", Stores: []domain.StoreStock{{City: "Минск", InStock: true}}},
					{Source: "belkniga", Title: "Преступление и наказание. Издание 2", URL: "https://b/2", Stores: []domain.StoreStock{{City: "Брест", InStock: true}}},
					{Source: "belkniga", Title: "Преступление и наказание", URL: "https://b/3", Stores: []domain.StoreStock{{City: "Минск", InStock: true}}},
				},
			},
			stubStoreProvider{name: "broken_store", err: errors.New("boom")},
		},
		[]DigitalProvider{
			stubDigitalProvider{
				name: "wikisource",
				books: []domain.DigitalBook{
					{Source: "wikisource.ru", Title: "Постановление Совета Министров", ReaderURL: "https://w/noise"},
					{Source: "wikisource.ru", Title: "Преступление и наказание (Достоевский)", ReaderURL: "https://w/ok"},
				},
			},
		},
		nil,
		time.Second,
		time.Minute,
		logger,
	)

	res, err := f.Search(context.Background(), "Преступление и наказание")
	if err != nil {
		t.Fatalf("Search err: %v", err)
	}
	if len(res.Offers) != 2 || res.Offers[0].Title != "Преступление и наказание" {
		t.Fatalf("expected 2 relevant offers with Minsk match first and noise removed, got %+v", res.Offers)
	}
	if len(res.Digital) != 1 || res.Digital[0].Title != "Преступление и наказание (Достоевский)" {
		t.Fatalf("expected unrelated digital decree filtered out, got %+v", res.Digital)
	}
	m := f.Metrics()
	if m.SearchesTotal != 1 || m.CacheMissesTotal != 1 || m.ProviderErrorsTotal != 1 {
		t.Fatalf("unexpected metrics snapshot: %+v", m)
	}
}

func TestFinder_CacheTTLDegradationAndOutageProtection(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	t.Run("partial failure uses degraded cache TTL", func(t *testing.T) {
		cache := &memCache{data: make(map[string]domain.SearchResult)}
		f := NewFinder(
			[]StoreProvider{
				stubStoreProvider{name: "belkniga", offers: []domain.BookOffer{{Source: "belkniga", Title: "1984", URL: "https://b/1"}}},
				stubStoreProvider{name: "chitatel", err: errors.New("timeout")},
			},
			nil,
			cache,
			time.Second,
			30*time.Minute,
			logger,
		)

		if _, err := f.Search(context.Background(), "1984"); err != nil {
			t.Fatalf("Search err: %v", err)
		}
		if cache.putCount != 1 {
			t.Fatalf("expected PutCachedSearch called once, got %d", cache.putCount)
		}
		if cache.lastTTL != degradedCacheTTL {
			t.Fatalf("expected degraded TTL %v on partial failure, got %v", degradedCacheTTL, cache.lastTTL)
		}
	})

	t.Run("full success uses full cache TTL", func(t *testing.T) {
		cache := &memCache{data: make(map[string]domain.SearchResult)}
		f := NewFinder(
			[]StoreProvider{
				stubStoreProvider{name: "belkniga", offers: []domain.BookOffer{{Source: "belkniga", Title: "1984", URL: "https://b/1"}}},
			},
			nil,
			cache,
			time.Second,
			30*time.Minute,
			logger,
		)

		if _, err := f.Search(context.Background(), "1984"); err != nil {
			t.Fatalf("Search err: %v", err)
		}
		if cache.lastTTL != 30*time.Minute {
			t.Fatalf("expected full TTL 30m, got %v", cache.lastTTL)
		}
	})

	t.Run("all stores failed skips caching even when digital exists", func(t *testing.T) {
		cache := &memCache{data: make(map[string]domain.SearchResult)}
		f := NewFinder(
			[]StoreProvider{
				stubStoreProvider{name: "belkniga", err: errors.New("503")},
				stubStoreProvider{name: "chitatel", err: errors.New("timeout")},
			},
			[]DigitalProvider{
				stubDigitalProvider{name: "archive.org", books: []domain.DigitalBook{{Source: "archive.org", Title: "1984", ReaderURL: "https://archive.org/1"}}},
			},
			cache,
			time.Second,
			30*time.Minute,
			logger,
		)

		res, err := f.Search(context.Background(), "1984")
		if err != nil {
			t.Fatalf("Search err: %v", err)
		}
		if len(res.Digital) != 1 || len(res.FailedSources) != 2 {
			t.Fatalf("expected 1 digital book and 2 failed stores, got %+v", res)
		}
		if cache.putCount != 0 {
			t.Fatalf("expected PutCachedSearch skipped when all physical stores failed, got putCount=%d", cache.putCount)
		}
	})

	t.Run("cache lookup error falls back to live search", func(t *testing.T) {
		cache := &memCache{data: make(map[string]domain.SearchResult), getErr: errors.New("db unavailable")}
		f := NewFinder(
			[]StoreProvider{
				stubStoreProvider{name: "belkniga", offers: []domain.BookOffer{{Source: "belkniga", Title: "1984", URL: "https://b/1"}}},
			},
			nil,
			cache,
			time.Second,
			30*time.Minute,
			logger,
		)

		res, err := f.Search(context.Background(), "1984")
		if err != nil {
			t.Fatalf("expected live search fallback on cache error, got err=%v", err)
		}
		if len(res.Offers) != 1 || res.FromCache {
			t.Fatalf("expected live offers on cache error, got %+v", res)
		}
	})
}

func TestDeduplicateDigital_MergesFormatsOnDuplicateReaderURL(t *testing.T) {
	in := []domain.DigitalBook{
		{
			Source:    "openlibrary",
			Title:     "Pride and Prejudice",
			ReaderURL: "https://archive.org/details/prideprejudice00austuoft",
			PDFURL:    "https://archive.org/download/prideprejudice00austuoft/prideprejudice00austuoft.pdf",
		},
		{
			Source:    "archive.org",
			Title:     "Pride and Prejudice",
			Author:    "Jane Austen",
			CoverURL:  "https://covers.openlibrary.org/b/id/1-L.jpg",
			ReaderURL: "https://archive.org/details/prideprejudice00austuoft",
			EPUBURL:   "https://archive.org/download/prideprejudice00austuoft/prideprejudice00austuoft.epub",
		},
	}

	out := deduplicateDigital(in)
	if len(out) != 1 {
		t.Fatalf("expected 1 merged entry, got %d", len(out))
	}
	if out[0].PDFURL == "" || out[0].EPUBURL == "" || out[0].Author != "Jane Austen" || out[0].CoverURL == "" {
		t.Fatalf("expected merged PDF, EPUB, Author, and CoverURL, got %+v", out[0])
	}
}

type scriptStoreProvider struct {
	name    string
	calls   atomic.Int32
	mu      sync.Mutex
	queries []string
	fn      func(query string) ([]domain.BookOffer, error)
}

func (s *scriptStoreProvider) Name() string { return s.name }
func (s *scriptStoreProvider) Search(_ context.Context, query string) ([]domain.BookOffer, error) {
	s.calls.Add(1)
	s.mu.Lock()
	s.queries = append(s.queries, query)
	s.mu.Unlock()
	return s.fn(query)
}

func TestFinder_FallbackKeywordRecovery(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	st := &scriptStoreProvider{
		name: "belkniga",
		fn: func(q string) ([]domain.BookOffer, error) {
			if q == "Harry Poter" {
				return nil, nil
			}
			if q == "harry" {
				return []domain.BookOffer{
					{Source: "belkniga", Title: "Dirty Harry", URL: "https://b/dirty"},
					{Source: "belkniga", Title: "Harry Potter and the Philosopher's Stone", URL: "https://b/hp"},
				}, nil
			}
			return nil, nil
		},
	}

	f := NewFinder([]StoreProvider{st}, nil, nil, 6*time.Second, time.Minute, logger)
	res, err := f.Search(context.Background(), "Harry Poter")
	if err != nil {
		t.Fatalf("Search err: %v", err)
	}
	if res.FallbackQuery != "harry" {
		t.Fatalf("expected FallbackQuery=%q, got %q", "harry", res.FallbackQuery)
	}
	if len(res.Offers) != 1 || res.Offers[0].Title != "Harry Potter and the Philosopher's Stone" {
		t.Fatalf("expected only Harry Potter kept (Dirty Harry blocked by strict filter), got %+v", res.Offers)
	}
}

func TestFinder_FallbackTranslitRecovery(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	st := &scriptStoreProvider{
		name: "belkniga",
		fn: func(q string) ([]domain.BookOffer, error) {
			if q == "достоевский идиот" {
				return []domain.BookOffer{
					{Source: "belkniga", Title: "Идиот. Федор Достоевский", URL: "https://b/idiot"},
				}, nil
			}
			return nil, nil
		},
	}

	f := NewFinder([]StoreProvider{st}, nil, nil, 6*time.Second, time.Minute, logger)
	res, err := f.Search(context.Background(), "Dostoevsky Idiot")
	if err != nil {
		t.Fatalf("Search err: %v", err)
	}
	if res.FallbackQuery != "достоевский идиот" {
		t.Fatalf("expected translit fallback query, got %q", res.FallbackQuery)
	}
	if len(res.Offers) != 1 || res.Offers[0].Title != "Идиот. Федор Достоевский" {
		t.Fatalf("expected Russian Idiot recovered via translit, got %+v", res.Offers)
	}
}

func TestFinder_FallbackSkippedWhenBudgetLowOrAllStoresFailed(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	t.Run("low budget skips fallback", func(t *testing.T) {
		st := &scriptStoreProvider{
			name: "belkniga",
			fn:   func(string) ([]domain.BookOffer, error) { return nil, nil },
		}
		f := NewFinder([]StoreProvider{st}, nil, nil, 100*time.Millisecond, time.Minute, logger)
		if _, err := f.Search(context.Background(), "Harry Poter"); err != nil {
			t.Fatalf("Search err: %v", err)
		}
		if got := st.calls.Load(); got != 1 {
			t.Fatalf("expected only 1 call (fallback skipped on low budget), got %d", got)
		}
	})

	t.Run("all stores failed skips fallback", func(t *testing.T) {
		st := &scriptStoreProvider{
			name: "belkniga",
			fn:   func(string) ([]domain.BookOffer, error) { return nil, errors.New("503") },
		}
		f := NewFinder([]StoreProvider{st}, nil, nil, 6*time.Second, time.Minute, logger)
		if _, err := f.Search(context.Background(), "Harry Poter"); err != nil {
			t.Fatalf("Search err: %v", err)
		}
		if got := st.calls.Load(); got != 1 {
			t.Fatalf("expected only 1 call (fallback skipped when all stores failed), got %d", got)
		}
	})
}

func TestFinder_StrictDigitalBlocksSingleWordNoise(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	f := NewFinder(
		nil,
		[]DigitalProvider{
			stubDigitalProvider{
				name: "wikisource",
				books: []domain.DigitalBook{
					{Source: "wikisource.ru", Title: "Мастер Иоганн Вахт (Гофман; Бекетова)", ReaderURL: "https://w/noise"},
					{Source: "archive.org", Title: "Мастер и Маргарита", ReaderURL: "https://a/ok"},
				},
			},
		},
		nil,
		time.Second,
		time.Minute,
		logger,
	)

	res, err := f.Search(context.Background(), "Мастер и Маргарита")
	if err != nil {
		t.Fatalf("Search err: %v", err)
	}
	if len(res.Digital) != 1 || res.Digital[0].Title != "Мастер и Маргарита" {
		t.Fatalf("expected strict digital filter to block single-word noise, got %+v", res.Digital)
	}
}
