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

func TestClient_SanitizesLuceneQueryAndChecksHeadersAndErrors(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{`1984 )`, `1984`},
		{`C++ "primer`, `C++ primer`},
		{`"Война [и] {мир}\"`, `Война и мир`},
		{`()[]"{}`, ``},
	}
	for _, tc := range cases {
		if got := sanitizeLuceneQuery(tc.in); got != tc.want {
			t.Fatalf("sanitizeLuceneQuery(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	var seenQ, seenUA string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenUA = r.Header.Get("User-Agent")
		seenQ = r.URL.Query().Get("q")
		_, _ = w.Write([]byte(`{"response": {"docs": []}}`))
	}))
	defer srv.Close()

	c := NewClient(srv.Client())
	c.baseURL = srv.URL

	if _, err := c.Search(context.Background(), `C++ "primer )`); err != nil {
		t.Fatalf("Search err: %v", err)
	}
	if !strings.Contains(seenUA, "BookFinderBY") {
		t.Fatalf("expected BookFinderBY User-Agent, got %q", seenUA)
	}
	if seenQ != `title:(C++ primer) AND mediatype:texts` {
		t.Fatalf("unexpected sanitized Lucene query: %q", seenQ)
	}

	// Only Lucene punctuation should short-circuit without HTTP error.
	if books, err := c.Search(context.Background(), `()""`); err != nil || len(books) != 0 {
		t.Fatalf("expected empty nil result for punctuation-only query, got books=%+v err=%v", books, err)
	}

	for _, status := range []int{http.StatusTooManyRequests, http.StatusInternalServerError} {
		errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
		}))
		cErr := NewClient(errSrv.Client())
		cErr.baseURL = errSrv.URL
		_, err := cErr.Search(context.Background(), "1984")
		errSrv.Close()
		if err == nil {
			t.Fatalf("expected error on HTTP %d", status)
		}
	}
}
