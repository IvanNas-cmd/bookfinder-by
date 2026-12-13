package archive

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestClient_SearchResolvesPDFAndEPUB(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/advancedsearch.php":
			_, _ = w.Write([]byte(`{
				"response": {
					"docs": [{
						"identifier": "thinkpython2e",
						"title": "Think Python 2e",
						"creator": ["Allen B. Downey"],
						"language": "eng"
					}]
				}
			}`))
		case r.URL.Path == "/metadata/thinkpython2e":
			_, _ = w.Write([]byte(`{
				"files": [
					{"name": "thinkpython2.pdf", "format": "Text PDF"},
					{"name": "thinkpython2.epub", "format": "EPUB"}
				]
			}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := NewClient(srv.Client())
	c.baseURL = srv.URL

	books, err := c.Search(context.Background(), "Think Python")
	if err != nil {
		t.Fatalf("Search failed: %v", err)
	}
	if len(books) != 1 {
		t.Fatalf("expected 1 book, got %d", len(books))
	}
	b := books[0]
	if b.Author != "Allen B. Downey" {
		t.Fatalf("unexpected author: %q", b.Author)
	}
	if !strings.HasSuffix(b.PDFURL, "/download/thinkpython2e/thinkpython2.pdf") {
		t.Fatalf("unexpected PDFURL: %q", b.PDFURL)
	}
	if !strings.HasSuffix(b.EPUBURL, "/download/thinkpython2e/thinkpython2.epub") {
		t.Fatalf("unexpected EPUBURL: %q", b.EPUBURL)
	}
}
