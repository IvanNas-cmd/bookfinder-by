//go:build integration

package test

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/IvanNas-cmd/bookfinder-by/internal/provider/archive"
	"github.com/IvanNas-cmd/bookfinder-by/internal/provider/bitrix"
	"github.com/IvanNas-cmd/bookfinder-by/internal/provider/openlibrary"
	"github.com/IvanNas-cmd/bookfinder-by/internal/provider/wikisource"
	"github.com/IvanNas-cmd/bookfinder-by/internal/service"
)

// TestLiveProvidersContract verifies that real upstream bookstores and public APIs
// still return valid offers, Minsk store addresses, cover images, and digital links.
// Run with: go test -tags=integration -v ./test/...
func TestLiveProvidersContract(t *testing.T) {
	httpClient := &http.Client{Timeout: 12 * time.Second}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	finder := service.NewFinder(
		[]service.StoreProvider{
			bitrix.NewBelkniga(httpClient),
			bitrix.NewBukvaeshka(httpClient),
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

	res, err := finder.Search(context.Background(), "Преступление и наказание")
	if err != nil {
		t.Fatalf("live search error: %v", err)
	}
	if len(res.Offers) == 0 {
		t.Fatalf("expected physical bookstore offers, got 0 (failed=%v)", res.FailedSources)
	}
	hasMinsk := false
	hasCover := false
	for _, o := range res.Offers {
		if o.CoverURL != "" {
			hasCover = true
		}
		for _, s := range o.Stores {
			if s.IsMinsk() && s.InStock {
				hasMinsk = true
			}
		}
	}
	if !hasMinsk {
		t.Errorf("expected at least one Minsk store in stock")
	}
	if !hasCover {
		t.Errorf("expected at least one cover image URL")
	}
	if len(res.Digital) == 0 {
		t.Errorf("expected at least one legal digital link (wikisource/archive/openlibrary)")
	}
	t.Logf("LIVE OK: offers=%d digital=%d failed=%v top_title=%q cover=%q",
		len(res.Offers), len(res.Digital), res.FailedSources, res.Offers[0].Title, res.Offers[0].CoverURL)
}
