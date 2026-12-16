//go:build integration

package test

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/IvanNas-cmd/bookfinder-by/internal/provider/archive"
	"github.com/IvanNas-cmd/bookfinder-by/internal/provider/bitrix"
	"github.com/IvanNas-cmd/bookfinder-by/internal/provider/chitatel"
	"github.com/IvanNas-cmd/bookfinder-by/internal/provider/officeton"
	"github.com/IvanNas-cmd/bookfinder-by/internal/provider/openlibrary"
	"github.com/IvanNas-cmd/bookfinder-by/internal/provider/storeutil"
	"github.com/IvanNas-cmd/bookfinder-by/internal/provider/wikisource"
	"github.com/IvanNas-cmd/bookfinder-by/internal/service"
)

// TestLiveProvidersContract verifies real Belarusian bookstores (including English originals)
// and filtered open-access digital libraries.
// Run with: go test -tags=integration -v ./test/...
func TestLiveProvidersContract(t *testing.T) {
	httpClient := storeutil.NewHTTPClient(12 * time.Second)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	finder := service.NewFinder(
		[]service.StoreProvider{
			bitrix.NewBelkniga(httpClient),
			bitrix.NewBukvaeshka(httpClient),
			officeton.NewClient(httpClient),
			chitatel.NewClient(httpClient),
		},
		[]service.DigitalProvider{
			wikisource.NewClient(httpClient),
			archive.NewClient(httpClient),
			openlibrary.NewClient(httpClient),
		},
		nil,
		15*time.Second,
		time.Minute,
		logger,
	)

	t.Run("Russian classic Dostoevsky Idiot", func(t *testing.T) {
		res, err := finder.Search(context.Background(), "Достоевский Идиот")
		if err != nil {
			t.Fatalf("live search error: %v", err)
		}
		if len(res.Offers) == 0 {
			t.Fatalf("expected offers, got 0 (failed=%v)", res.FailedSources)
		}
		for _, o := range res.Offers {
			if strings.Contains(strings.ToLower(o.Title), "безумное искусство") {
				t.Fatalf("noise leak in offers: %q", o.Title)
			}
		}
		t.Logf("IDIOT OK: offers=%d digital=%d top=%q failed=%v", len(res.Offers), len(res.Digital), res.Offers[0].Title, res.FailedSources)
	})

	t.Run("English originals Harry Potter", func(t *testing.T) {
		res, err := finder.Search(context.Background(), "Harry Potter")
		if err != nil {
			t.Fatalf("live search error: %v", err)
		}
		enCount := 0
		for _, o := range res.Offers {
			if o.IsOriginalEnglish() {
				enCount++
			}
		}
		if enCount == 0 {
			t.Fatalf("expected English original editions in Minsk stores, got offers=%+v", res.Offers)
		}
		t.Logf("HP EN OK: total_offers=%d en_originals=%d top=%q source=%s failed=%v",
			len(res.Offers), enCount, res.Offers[0].Title, res.Offers[0].Source, res.FailedSources)
	})

	t.Run("1984 without textbook or Soviet decree noise", func(t *testing.T) {
		res, err := finder.Search(context.Background(), "1984")
		if err != nil {
			t.Fatalf("live search error: %v", err)
		}
		for _, o := range res.Offers {
			low := strings.ToLower(o.Title)
			if strings.Contains(low, "сборник задач") || strings.Contains(low, "самоучитель") {
				t.Fatalf("store noise leaked into 1984 results: %q", o.Title)
			}
		}
		for _, d := range res.Digital {
			low := strings.ToLower(d.Title)
			if strings.Contains(low, "постановление") || strings.Contains(low, "приказ") || strings.Contains(low, "financial times") {
				t.Fatalf("digital noise leaked into 1984 results: %q", d.Title)
			}
		}
		t.Logf("1984 OK: offers=%d digital=%d failed=%v", len(res.Offers), len(res.Digital), res.FailedSources)
	})
}
