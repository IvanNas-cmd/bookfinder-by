package chitatel

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/IvanNas-cmd/bookfinder-by/internal/domain"
)

func TestClient_SearchParsesEnglishBookAndStock(t *testing.T) {
	const searchHTML = `
<html><body>
  <div class="col-product-item">
    <a href="/catalog/book/346375">Harry Potter 1 and the Philosopher's Stone Роулинг Джоан (2014)</a>
    <div class="price">48.13 BYN</div>
  </div>
</body></html>`

	const detailHTML = `
<html><head>
  <meta property="og:image" content="https://chitatel.by/storage/thumbs/hp1.jpeg" />
  <meta property="og:description" content="Harry Potter has never even heard of Hogwarts when the letters start dropping." />
</head><body>
  <h1>Harry Potter 1 and the Philosopher's Stone</h1>
  <div class="row-price"><div class="price old">53.48 BYN</div><div class="price">48.13 BYN</div></div>
  <link itemprop="availability" href="https://schema.org/InStock" />
  <div class="row">
    <div class="col param-title">Автор</div><div class="col">Роулинг Джоан</div>
  </div>
  <div class="row">
    <div class="col param-title">Язык</div><div class="col">Английский</div>
  </div>
</body></html>`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/searchnew" {
			_, _ = w.Write([]byte(searchHTML))
			return
		}
		_, _ = w.Write([]byte(detailHTML))
	}))
	defer srv.Close()

	c := NewClient(srv.Client())
	c.baseURL = srv.URL

	offers, err := c.Search(context.Background(), "Harry Potter")
	if err != nil || len(offers) != 1 {
		t.Fatalf("Search failed: offers=%d err=%v", len(offers), err)
	}
	got := offers[0]
	if got.Language != domain.LangEN || got.Author != "Роулинг Джоан" || got.PriceBYN != "48.13" {
		t.Fatalf("unexpected book fields: %+v", got)
	}
	if got.MinskStoresCount() != 1 {
		t.Fatalf("expected Minsk pickup store in stock, got %+v", got.Stores)
	}
}
