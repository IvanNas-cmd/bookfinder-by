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
	if seenQ != `title:(C++ primer) AND mediatype:texts AND NOT access-restricted-item:true AND NOT collection:newspapers AND NOT collection:newsstand` {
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

func TestClient_SkipsRestrictedPrivateAndDRMFiles(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/advancedsearch.php":
			_, _ = w.Write([]byte(`{
				"response": {
					"docs": [
						{"identifier": "restricted_doc", "title": "1984 Restricted", "access-restricted-item": "true"},
						{"identifier": "private_drm_doc", "title": "1984 Borrow", "access-restricted-item": false},
						{"identifier": "open_doc", "title": "1984 Open Edition", "creator": "George Orwell", "language": "eng"}
					]
				}
			}`))
		case "/metadata/private_drm_doc":
			_, _ = w.Write([]byte(`{
				"metadata": {"access-restricted-item": "false"},
				"files": [
					{"name": "secret.pdf", "format": "Text PDF", "private": "true"},
					{"name": "book_encrypted.pdf", "format": "ACS Encrypted PDF"},
					{"name": "book_lcp.epub", "format": "LCP Encrypted EPUB"}
				]
			}`))
		case "/metadata/open_doc":
			_, _ = w.Write([]byte(`{
				"metadata": {"access-restricted-item": "false"},
				"files": [
					{"name": "subdir/book file.pdf", "format": "Text PDF"},
					{"name": "book.epub", "format": "EPUB"}
				]
			}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := NewClient(srv.Client())
	c.baseURL = srv.URL

	books, err := c.Search(context.Background(), "1984")
	if err != nil {
		t.Fatalf("Search failed: %v", err)
	}
	if len(books) != 1 || books[0].Title != "1984 Open Edition" {
		t.Fatalf("expected only open_doc returned, got %+v", books)
	}
	if !strings.HasSuffix(books[0].PDFURL, "/download/open_doc/subdir/book%20file.pdf") {
		t.Fatalf("expected preserved subdirectory slash in PDFURL, got %q", books[0].PDFURL)
	}
	if !strings.HasSuffix(books[0].EPUBURL, "/download/open_doc/book.epub") {
		t.Fatalf("expected EPUBURL, got %q", books[0].EPUBURL)
	}
}
