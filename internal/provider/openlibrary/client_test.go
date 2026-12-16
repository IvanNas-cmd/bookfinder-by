package openlibrary

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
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

func TestClient_ParallelExecutionAndGutendexTimeoutIsolation(t *testing.T) {
	olSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.Header.Get("User-Agent"), "BookFinderBY") {
			t.Errorf("expected BookFinderBY User-Agent, got %q", r.Header.Get("User-Agent"))
		}
		if r.URL.Query().Get("limit") != "8" {
			t.Errorf("expected limit=8 for higher open-access recall, got %q", r.URL.Query().Get("limit"))
		}
		_, _ = w.Write([]byte(`{
			"docs": [
				{"title": "Crime and Punishment (Locked 1)", "author_name": ["Dostoevsky"], "key": "/works/1"},
				{"title": "Crime and Punishment (Locked 2)", "author_name": ["Dostoevsky"], "key": "/works/2"},
				{"title": "Crime and Punishment (Locked 3)", "author_name": ["Dostoevsky"], "key": "/works/3"},
				{
					"title": "Crime and Punishment",
					"author_name": ["Fyodor Dostoevsky"],
					"key": "/works/OL123W",
					"ia": ["crimepunishment00dost"],
					"public_scan_b": true,
					"language": ["eng"]
				}
			]
		}`))
	}))
	defer olSrv.Close()

	gSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.Header.Get("User-Agent"), "BookFinderBY") {
			t.Errorf("expected BookFinderBY User-Agent, got %q", r.Header.Get("User-Agent"))
		}
		select {
		case <-time.After(400 * time.Millisecond):
		case <-r.Context().Done():
			return
		}
		_, _ = w.Write([]byte(`{"results": []}`))
	}))
	defer gSrv.Close()

	c := NewClient(olSrv.Client())
	c.openLibraryURL = olSrv.URL
	c.gutendexURL = gSrv.URL
	c.gutendexTimeout = 60 * time.Millisecond

	start := time.Now()
	books, err := c.Search(context.Background(), "Crime and Punishment")
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("expected OpenLibrary fallback when Gutendex times out, got err=%v", err)
	}
	if elapsed > 250*time.Millisecond {
		t.Fatalf("expected Gutendex sub-timeout to cap latency well under 250ms, took %v", elapsed)
	}
	if len(books) != 1 || books[0].Source != "openlibrary" {
		t.Fatalf("expected 1 openlibrary book from 4th doc, got %+v", books)
	}
}

func TestClient_BothProvidersFailReturnsError(t *testing.T) {
	olSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer olSrv.Close()

	gSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer gSrv.Close()

	c := NewClient(olSrv.Client())
	c.openLibraryURL = olSrv.URL
	c.gutendexURL = gSrv.URL

	if _, err := c.Search(context.Background(), "Crime and Punishment"); err == nil {
		t.Fatalf("expected error when both OpenLibrary and Gutendex fail")
	}
}
