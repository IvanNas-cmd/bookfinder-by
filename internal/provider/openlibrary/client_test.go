package openlibrary

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestClient_SearchOpenLibraryAndGutendex(t *testing.T) {
	olSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{
			"docs": [{
				"title": "Crime and Punishment",
				"author_name": ["Fyodor Dostoevsky"],
				"key": "/works/OL123W",
				"cover_i": 555,
				"ia": ["crimepunishment00dost"],
				"public_scan_b": true,
				"language": ["eng"]
			}]
		}`))
	}))
	defer olSrv.Close()

	gSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{
			"results": [{
				"title": "Crime and Punishment",
				"authors": [{"name": "Dostoyevsky, Fyodor"}],
				"languages": ["en"],
				"formats": {
					"application/epub+zip": "https://www.gutenberg.org/ebooks/2554.epub.images",
					"text/html": "https://www.gutenberg.org/ebooks/2554.html.images"
				}
			}]
		}`))
	}))
	defer gSrv.Close()

	c := NewClient(olSrv.Client())
	c.openLibraryURL = olSrv.URL
	c.gutendexURL = gSrv.URL

	books, err := c.Search(context.Background(), "Crime and Punishment")
	if err != nil {
		t.Fatalf("Search failed: %v", err)
	}
	if len(books) != 2 {
		t.Fatalf("expected 2 books (gutendex + openlibrary), got %d", len(books))
	}
	if books[0].Source != "gutendex" || books[0].EPUBURL == "" {
		t.Fatalf("unexpected gutendex entry: %+v", books[0])
	}
	if books[1].Source != "openlibrary" || books[1].CoverURL == "" {
		t.Fatalf("unexpected openlibrary entry: %+v", books[1])
	}
}
