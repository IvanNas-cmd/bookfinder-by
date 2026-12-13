package wikisource

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestClient_SearchFiltersSubchaptersAndBuildsPDFLink(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{
			"query": {
				"search": [
					{"title": "Преступление и наказание/Часть I"},
					{"title": "Преступление и наказание (Достоевский)"}
				]
			}
		}`))
	}))
	defer srv.Close()

	c := NewClient(srv.Client())
	c.baseURL = srv.URL

	books, err := c.Search(context.Background(), "Преступление и наказание")
	if err != nil {
		t.Fatalf("Search failed: %v", err)
	}
	if len(books) != 1 {
		t.Fatalf("expected 1 top-level work (subchapter skipped), got %d", len(books))
	}
	if !strings.Contains(books[0].ReaderURL, "/wiki/") || !strings.Contains(books[0].PDFURL, "/api/rest_v1/page/pdf/") {
		t.Fatalf("unexpected URLs: %+v", books[0])
	}
}

func TestClient_HandlesUpstreamError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()

	c := NewClient(srv.Client())
	c.baseURL = srv.URL

	if _, err := c.Search(context.Background(), "test"); err == nil {
		t.Fatalf("expected error on HTTP 429")
	}
}
