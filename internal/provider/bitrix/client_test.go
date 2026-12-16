package bitrix

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestClient_SearchAndParseStores(t *testing.T) {
	const searchHTML = `
<html><body>
  <div class="catalog_item">
    <div class="item-title">
      <a href="/catalog/klassika/187175/"><span>Мастер и Маргарита. Михаил Булгаков</span></a>
    </div>
    <span class="price_value">34.50</span>
  </div>
</body></html>`

	const productHTML = `
<html><head>
  <meta property="og:image" content="https://belkniga.by:443/upload/iblock/cover.jpg" />
</head><body>
  <span class="price_value">34.50</span>
  <div id="desc"><div itemprop="description">Знаменитый роман Михаила Булгакова о любви, добре и зле в Москве 1930-х годов.</div></div>
  <script>
    $.ajax({url: "ajax/productStoreAmount.php", data: {'ELEMENT_ID': 187175, 'STORES': ['2', '3']}});
  </script>
</body></html>`

	const storesHTML = `
<div class="stores_block_wrap">
  <div class="stores_block">
    <a class="title_stores" href="#">ТЦ "Green city", Минск, ул. Притыцкого 156, 2 этаж</a>
    <div class="item-stock"><span class="value">В наличии (3)</span></div>
  </div>
  <div class="stores_block">
    <a class="title_stores" href="#">Асвета, г. Брест, пр. Машерова, д. 57</a>
    <div class="item-stock"><span class="value">Достаточно</span></div>
  </div>
</div>`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/catalog/":
			_, _ = w.Write([]byte(searchHTML))
		case "/catalog/klassika/187175/":
			_, _ = w.Write([]byte(productHTML))
		case "/ajax/productStoreAmount.php":
			if r.Method != http.MethodPost {
				t.Errorf("expected POST, got %s", r.Method)
			}
			_, _ = w.Write([]byte(storesHTML))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := NewClient("bukvaeshka", srv.URL, srv.Client())
	offers, err := client.Search(context.Background(), "Мастер и Маргарита")
	if err != nil {
		t.Fatalf("Search failed: %v", err)
	}
	if len(offers) != 1 {
		t.Fatalf("expected 1 offer, got %d", len(offers))
	}
	got := offers[0]
	if got.PriceBYN != "34.50" || len(got.Stores) != 2 {
		t.Fatalf("unexpected offer: %+v", got)
	}
	if got.CoverURL != "https://belkniga.by/upload/iblock/cover.jpg" {
		t.Fatalf("expected normalized cover URL, got %q", got.CoverURL)
	}
	if got.Description == "" {
		t.Fatalf("expected non-empty book description")
	}
	if !got.Stores[0].IsMinsk() || got.Stores[0].City != "Минск" {
		t.Fatalf("expected first store in Minsk: %+v", got.Stores[0])
	}
	if got.Stores[1].City != "Брест" || !got.Stores[1].InStock {
		t.Fatalf("expected second store in Brest in stock: %+v", got.Stores[1])
	}
}

func TestClient_EdgeCasesGalleryPriorityAndSEOSkip(t *testing.T) {
	const searchHTML = `<div class="catalog_item"><div class="item-title"><a href="/catalog/1/">Книга</a></div></div>`
	const prodHTML = `
<html><head>
  <meta property="og:image" content="https://site.by/upload/iblock/small_thumb.jpg" />
  <meta property="og:description" content="Купить книгу в интернет-магазине Belkniga.by с доставкой почтой по Беларуси!" />
</head><body>
  <div class="product-detail-gallery">
    <a class="fancy" href="/upload/iblock/full_hires.jpg">Photo</a>
  </div>
</body></html>`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/catalog/" {
			_, _ = w.Write([]byte(searchHTML))
			return
		}
		_, _ = w.Write([]byte(prodHTML))
	}))
	defer srv.Close()

	c := NewClient("bukvaeshka", srv.URL, srv.Client())
	offers, err := c.Search(context.Background(), "Книга")
	if err != nil || len(offers) != 1 {
		t.Fatalf("Search failed: offers=%d err=%v", len(offers), err)
	}
	if offers[0].CoverURL != srv.URL+"/upload/iblock/full_hires.jpg" {
		t.Fatalf("expected full gallery image over og:image, got %q", offers[0].CoverURL)
	}
	if offers[0].Description != "" {
		t.Fatalf("expected SEO boilerplate skipped, got %q", offers[0].Description)
	}

	// Upstream 503 should return an error cleanly.
	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer errSrv.Close()
	cErr := NewClient("belkniga", errSrv.URL, errSrv.Client())
	if _, err := cErr.Search(context.Background(), "Книга"); err == nil {
		t.Fatalf("expected error on HTTP 503")
	}
}

func TestClient_DetailTimeoutDegradesGracefully(t *testing.T) {
	const searchHTML = `<div class="catalog_item"><div class="item-title"><a href="/catalog/1/">Идиот</a></div><span class="price_value">22.50</span></div>`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/catalog/" {
			_, _ = w.Write([]byte(searchHTML))
			return
		}
		select {
		case <-time.After(300 * time.Millisecond):
		case <-r.Context().Done():
			return
		}
		_, _ = w.Write([]byte(`<html><body></body></html>`))
	}))
	defer srv.Close()

	c := NewClient("belkniga", srv.URL, srv.Client())
	c.detailTimeout = 50 * time.Millisecond

	start := time.Now()
	offers, err := c.Search(context.Background(), "Идиот")
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("expected Search to degrade gracefully on slow detail page, got err=%v", err)
	}
	if elapsed > 200*time.Millisecond {
		t.Fatalf("expected Search bounded well below 200ms, took %v", elapsed)
	}
	if len(offers) != 1 || offers[0].Title != "Идиот" || offers[0].PriceBYN != "22.50" {
		t.Fatalf("expected offer preserved from search HTML, got %+v", offers)
	}
}
