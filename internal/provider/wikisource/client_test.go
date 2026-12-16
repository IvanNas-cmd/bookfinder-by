package wikisource

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestClient_SearchPromotesSubchapterSkipsDisambiguationAndUsesWsExport(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("generator") != "search" || r.URL.Query().Get("prop") != "categories" {
			t.Errorf("expected generator=search and prop=categories, got %s", r.URL.RawQuery)
		}
		_, _ = w.Write([]byte(`{
			"query": {
				"pages": {
					"1": {
						"index": 1,
						"title": "Преступление и наказание",
						"categories": [{"title": "Категория:Многозначные термины"}]
					},
					"2": {
						"index": 2,
						"title": "ЭСБЕ/Преступление и наказание",
						"categories": []
					},
					"3": {
						"index": 3,
						"title": "О романе «Преступление и наказание» (Марков)",
						"categories": []
					},
					"4": {
						"index": 4,
						"title": "Преступление и наказание (Достоевский)/Эпилог/I",
						"categories": []
					},
					"5": {
						"index": 5,
						"title": "Преступление и наказание (Достоевский)/Часть I/Глава I",
						"categories": []
					}
				}
			}
		}`))
	}))
	defer srv.Close()

	c := NewClient(srv.Client())
	c.baseURL = srv.URL
	c.exportBaseURL = "https://ws-export.wmcloud.org"

	books, err := c.Search(context.Background(), "Преступление и наказание")
	if err != nil {
		t.Fatalf("Search failed: %v", err)
	}
	if len(books) != 1 {
		t.Fatalf("expected 1 deduplicated root work (disambiguation/ESBE/commentary skipped), got %+v", books)
	}
	got := books[0]
	if got.Title != "Преступление и наказание (Достоевский)" {
		t.Fatalf("expected promoted root title, got %q", got.Title)
	}
	if got.PDFURL != "" {
		t.Fatalf("expected empty PDFURL (no 1-page rest_v1 PDF), got %q", got.PDFURL)
	}
	if !strings.HasPrefix(got.EPUBURL, "https://ws-export.wmcloud.org/?format=epub&lang=ru&page=") {
		t.Fatalf("expected ws-export EPUB URL, got %q", got.EPUBURL)
	}
	if !strings.Contains(got.ReaderURL, "/wiki/") || strings.Contains(got.ReaderURL, "Эпилог") {
		t.Fatalf("expected root ReaderURL without chapter path, got %q", got.ReaderURL)
	}
}

func TestClient_LatinQueryUsesEnglishWikisource(t *testing.T) {
	enSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{
			"query": {
				"pages": {
					"10": {
						"index": 1,
						"title": "Pride and Prejudice (1817)/Chapter 1",
						"categories": [{"title": "Category:Subpages"}]
					}
				}
			}
		}`))
	}))
	defer enSrv.Close()

	ruSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Fatalf("did not expect RU wikisource called for Latin query")
	}))
	defer ruSrv.Close()

	c := NewClient(enSrv.Client())
	c.baseURL = ruSrv.URL
	c.enBaseURL = enSrv.URL

	books, err := c.Search(context.Background(), "Pride and Prejudice")
	if err != nil {
		t.Fatalf("Search failed: %v", err)
	}
	if len(books) != 1 {
		t.Fatalf("expected 1 English wikisource book, got %+v", books)
	}
	if books[0].Source != "wikisource.en" || books[0].Language != "en" {
		t.Fatalf("unexpected source/lang: %+v", books[0])
	}
	if !strings.Contains(books[0].EPUBURL, "format=epub&lang=en&page=Pride_and_Prejudice_%281817%29") {
		t.Fatalf("expected EN ws-export EPUBURL, got %q", books[0].EPUBURL)
	}
}

func TestClient_HandlesUpstreamError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()

	c := NewClient(srv.Client())
	c.baseURL = srv.URL

	if _, err := c.Search(context.Background(), "тест"); err == nil {
		t.Fatalf("expected error on HTTP 429")
	}
}

func TestClient_RejectsSingleWordNoiseForTwoWordQuery(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{
			"query": {
				"pages": {
					"1": {"index": 1, "title": "Мастер Иоганн Вахт (Гофман; Бекетова)", "categories": []}
				}
			}
		}`))
	}))
	defer srv.Close()

	c := NewClient(srv.Client())
	c.baseURL = srv.URL

	books, err := c.Search(context.Background(), "Мастер и Маргарита")
	if err != nil {
		t.Fatalf("Search failed: %v", err)
	}
	if len(books) != 0 {
		t.Fatalf("expected single-word noise rejected, got %+v", books)
	}
}
