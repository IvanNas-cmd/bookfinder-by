package service

import (
	"context"
	"errors"
	"io"
	"log/slog"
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
	data map[string]domain.SearchResult
}

func (m *memCache) GetCachedSearch(_ context.Context, q string) (domain.SearchResult, bool, error) {
	v, ok := m.data[q]
	if ok {
		v.FromCache = true
	}
	return v, ok, nil
}

func (m *memCache) PutCachedSearch(_ context.Context, q string, res domain.SearchResult, _ time.Duration) error {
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
					{Source: "archive.org", Title: "Master and Margarita", PDFURL: "https://archive.org/1.pdf", ReaderURL: "https://archive.org/details/1"},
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

func TestFinder_RelevanceSortingAndMetrics(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	f := NewFinder(
		[]StoreProvider{
			stubStoreProvider{
				name: "belkniga",
				offers: []domain.BookOffer{
					{Source: "belkniga", Title: "Белые ночи", Stores: []domain.StoreStock{{City: "Минск"}, {City: "Брест"}}},
					{Source: "belkniga", Title: "Преступление и наказание", Stores: []domain.StoreStock{{City: "Минск"}}},
				},
			},
			stubStoreProvider{name: "broken_store", err: errors.New("boom")},
		},
		nil,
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
		t.Fatalf("expected exact title match first, got %+v", res.Offers)
	}
	m := f.Metrics()
	if m.SearchesTotal != 1 || m.CacheMissesTotal != 1 || m.ProviderErrorsTotal != 1 {
		t.Fatalf("unexpected metrics snapshot: %+v", m)
	}
}
