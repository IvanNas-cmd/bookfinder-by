package openlibrary

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestClient_SearchOpenLibraryAndGutenbergOPDS(t *testing.T) {
	olSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("fields"); got == "" {
			t.Errorf("expected slim fields query param, got empty")
		}
		_, _ = w.Write([]byte(`{
			"docs": [{
				"title": "Crime and Punishment",
				"author_name": ["Fyodor Dostoevsky"],
				"key": "/works/OL123W",
				"cover_i": 555,
				"ia": ["crimepunishment00dost"],
				"public_scan_b": true,
				"ebook_access": "public",
				"language": ["eng"]
			}]
		}`))
	}))
	defer olSrv.Close()

	archSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/metadata/crimepunishment00dost" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{
			"metadata": {"access-restricted-item": "false"},
			"files": [
				{"name": "crimepunishment00dost.pdf", "format": "Text PDF"},
				{"name": "crimepunishment00dost.epub", "format": "EPUB"}
			]
		}`))
	}))
	defer archSrv.Close()

	gSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`<?xml version="1.0" encoding="utf-8"?>
<feed xmlns="http://www.w3.org/2005/Atom">
  <entry>
    <id>https://www.gutenberg.org/ebooks/2554.opds</id>
    <title>Crime and Punishment</title>
    <content type="text">Fyodor Dostoyevsky</content>
    <link type="application/atom+xml;profile=opds-catalog" rel="subsection" href="/ebooks/2554.opds"/>
  </entry>
</feed>`))
	}))
	defer gSrv.Close()

	c := NewClient(olSrv.Client())
	c.openLibraryURL = olSrv.URL
	c.gutenbergURL = gSrv.URL
	c.archiveBaseURL = archSrv.URL

	books, err := c.Search(context.Background(), "Crime and Punishment")
	if err != nil {
		t.Fatalf("Search failed: %v", err)
	}
	if len(books) != 2 {
		t.Fatalf("expected 2 books (gutenberg + openlibrary), got %d", len(books))
	}
	if books[0].Source != "gutenberg" || !strings.HasSuffix(books[0].EPUBURL, "/ebooks/2554.epub3.images") || !strings.HasSuffix(books[0].ReaderURL, "/ebooks/2554.html.images") {
		t.Fatalf("unexpected gutenberg entry: %+v", books[0])
	}
	if books[1].Source != "openlibrary" || books[1].CoverURL == "" || !strings.HasSuffix(books[1].PDFURL, "/crimepunishment00dost.pdf") || !strings.HasSuffix(books[1].EPUBURL, "/crimepunishment00dost.epub") {
		t.Fatalf("unexpected openlibrary entry: %+v", books[1])
	}
}

func TestClient_RejectsBorrowableAndPrintDisabled(t *testing.T) {
	olSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{
			"docs": [
				{
					"title": "Grokking Algorithms",
					"author_name": ["Aditya Bhargava"],
					"key": "/works/OL1W",
					"ia": ["grokkingalgorith0000bhar"],
					"public_scan_b": false,
					"ebook_access": "printdisabled",
					"language": ["eng"]
				},
				{
					"title": "1984",
					"author_name": ["George Orwell"],
					"key": "/works/OL2W",
					"ia": ["bwb_KS-393-950"],
					"public_scan_b": false,
					"ebook_access": "borrowable",
					"language": ["eng"]
				},
				{
					"title": "1984",
					"author_name": ["George Orwell"],
					"key": "/works/OL3W",
					"ia": [],
					"public_scan_b": true,
					"ebook_access": "no_ebook",
					"language": ["eng"]
				}
			]
		}`))
	}))
	defer olSrv.Close()

	gSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`<?xml version="1.0" encoding="utf-8"?><feed xmlns="http://www.w3.org/2005/Atom"></feed>`))
	}))
	defer gSrv.Close()

	archCalled := false
	archSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		archCalled = true
		w.WriteHeader(http.StatusNotFound)
	}))
	defer archSrv.Close()

	c := NewClient(olSrv.Client())
	c.openLibraryURL = olSrv.URL
	c.gutenbergURL = gSrv.URL
	c.archiveBaseURL = archSrv.URL

	books, err := c.Search(context.Background(), "Grokking Algorithms")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(books) != 0 {
		t.Fatalf("expected 0 books for borrowable/printdisabled/no_ebook records, got %+v", books)
	}
	if archCalled {
		t.Fatalf("did not expect archive metadata lookup for non-public OpenLibrary records")
	}
}

func TestClient_ParallelExecutionAndTimeoutIsolation(t *testing.T) {
	olSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.Header.Get("User-Agent"), "BookFinderBY") {
			t.Errorf("expected BookFinderBY User-Agent, got %q", r.Header.Get("User-Agent"))
		}
		if r.URL.Query().Get("limit") != "8" {
			t.Errorf("expected limit=8 for higher open-access recall, got %q", r.URL.Query().Get("limit"))
		}
		_, _ = w.Write([]byte(`{
			"docs": [
				{"title": "Crime and Punishment (Borrow)", "author_name": ["Dostoevsky"], "key": "/works/1", "ia": ["locked1"], "ebook_access": "borrowable", "public_scan_b": false},
				{
					"title": "Crime and Punishment",
					"author_name": ["Fyodor Dostoevsky"],
					"key": "/works/OL123W",
					"ia": ["crime_slow", "crime_fast"],
					"public_scan_b": true,
					"ebook_access": "public",
					"language": ["eng"]
				}
			]
		}`))
	}))
	defer olSrv.Close()

	archSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/metadata/crime_slow" {
			select {
			case <-time.After(400 * time.Millisecond):
			case <-r.Context().Done():
				return
			}
		}
		_, _ = w.Write([]byte(`{"metadata":{},"files":[{"name":"crime.pdf","format":"Text PDF"}]}`))
	}))
	defer archSrv.Close()

	gSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.Header.Get("User-Agent"), "BookFinderBY") {
			t.Errorf("expected BookFinderBY User-Agent, got %q", r.Header.Get("User-Agent"))
		}
		select {
		case <-time.After(400 * time.Millisecond):
		case <-r.Context().Done():
			return
		}
		_, _ = w.Write([]byte(`<?xml version="1.0" encoding="utf-8"?><feed xmlns="http://www.w3.org/2005/Atom"></feed>`))
	}))
	defer gSrv.Close()

	c := NewClient(olSrv.Client())
	c.openLibraryURL = olSrv.URL
	c.gutenbergURL = gSrv.URL
	c.archiveBaseURL = archSrv.URL
	c.gutenbergTimeout = 60 * time.Millisecond
	c.iaMetaTimeout = 60 * time.Millisecond

	start := time.Now()
	books, err := c.Search(context.Background(), "Crime and Punishment")
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("expected OpenLibrary fallback when Gutenberg times out, got err=%v", err)
	}
	if elapsed > 250*time.Millisecond {
		t.Fatalf("expected sub-timeouts to cap latency well under 250ms, took %v", elapsed)
	}
	if len(books) != 0 {
		t.Fatalf("expected 0 unverified books when iaMetaTimeout fired, got %+v", books)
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
	c.gutenbergURL = gSrv.URL

	if _, err := c.Search(context.Background(), "Crime and Punishment"); err == nil {
		t.Fatalf("expected error when both OpenLibrary and Gutenberg fail")
	}
}
