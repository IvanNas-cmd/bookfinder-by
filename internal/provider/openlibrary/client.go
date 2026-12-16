package openlibrary

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/IvanNas-cmd/bookfinder-by/internal/domain"
	"github.com/IvanNas-cmd/bookfinder-by/internal/provider/archive"
	"github.com/IvanNas-cmd/bookfinder-by/internal/provider/storeutil"
)

var reGutenbergID = regexp.MustCompile(`/ebooks/(\d+)`)

// Client queries Open Library (strictly public scans resolved to open Archive PDF/EPUB)
// and Project Gutenberg OPDS (direct EPUB + HTML reader).
type Client struct {
	openLibraryURL   string
	gutenbergURL     string
	archiveBaseURL   string
	httpClient       *http.Client
	maxResults       int
	gutenbergTimeout time.Duration
	iaMetaTimeout    time.Duration
}

// NewClient creates a combined Open Library + Project Gutenberg OPDS provider (both no-auth public APIs).
func NewClient(httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	return &Client{
		openLibraryURL:   "https://openlibrary.org",
		gutenbergURL:     "https://www.gutenberg.org",
		archiveBaseURL:   "https://archive.org",
		httpClient:       httpClient,
		maxResults:       3,
		gutenbergTimeout: 3 * time.Second,
		iaMetaTimeout:    2500 * time.Millisecond,
	}
}

// Name returns the provider identifier.
func (c *Client) Name() string { return "openlibrary" }

type olResponse struct {
	Docs []struct {
		Title       string   `json:"title"`
		AuthorName  []string `json:"author_name"`
		Key         string   `json:"key"`
		CoverID     int      `json:"cover_i"`
		IA          []string `json:"ia"`
		HasFulltext bool     `json:"has_fulltext"`
		PublicScanB bool     `json:"public_scan_b"`
		EbookAccess string   `json:"ebook_access"`
		Language    []string `json:"language"`
	} `json:"docs"`
}

type opdsFeed struct {
	Entries []struct {
		ID      string `xml:"id"`
		Title   string `xml:"title"`
		Content string `xml:"content"`
		Links   []struct {
			Rel  string `xml:"rel,attr"`
			Href string `xml:"href,attr"`
		} `xml:"link"`
	} `xml:"entry"`
}

// Search queries Open Library and Project Gutenberg OPDS concurrently, keeping only verified open downloads.
func (c *Client) Search(ctx context.Context, query string) ([]domain.DigitalBook, error) {
	gTimeout := c.gutenbergTimeout
	if gTimeout <= 0 {
		gTimeout = 3 * time.Second
	}
	gCtx, cancel := context.WithTimeout(ctx, gTimeout)
	defer cancel()

	var (
		olBooks []domain.DigitalBook
		gBooks  []domain.DigitalBook
		olErr   error
		gErr    error
		wg      sync.WaitGroup
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		olBooks, olErr = c.searchOpenLibrary(ctx, query)
	}()
	go func() {
		defer wg.Done()
		gBooks, gErr = c.searchGutenberg(gCtx, query)
	}()
	wg.Wait()

	if olErr != nil && gErr != nil {
		return nil, fmt.Errorf("openlibrary & gutenberg failed: %v; %v", olErr, gErr)
	}

	out := make([]domain.DigitalBook, 0, len(olBooks)+len(gBooks))
	out = append(out, gBooks...)
	out = append(out, olBooks...)
	if len(out) > c.maxResults {
		out = out[:c.maxResults]
	}
	return out, nil
}

func (c *Client) searchOpenLibrary(ctx context.Context, query string) ([]domain.DigitalBook, error) {
	u := fmt.Sprintf(
		"%s/search.json?q=%s&limit=8&fields=title,author_name,key,cover_i,ia,ebook_access,public_scan_b,language",
		strings.TrimRight(c.openLibraryURL, "/"), url.QueryEscape(query),
	)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", storeutil.BotUserAgent)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer storeutil.DrainAndClose(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("openlibrary status %d", resp.StatusCode)
	}

	var data olResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&data); err != nil {
		return nil, err
	}

	type olCandidate struct {
		title    string
		author   string
		coverURL string
		iaIDs    []string
		lang     string
	}
	var candidates []olCandidate
	for _, d := range data.Docs {
		// Strictly exclude borrowable, printdisabled, and no_ebook records.
		if d.EbookAccess != "public" || !d.PublicScanB || len(d.IA) == 0 {
			continue
		}
		title := strings.TrimSpace(d.Title)
		author := strings.Join(d.AuthorName, ", ")
		m := domain.ComputeMatch(query, title, author)
		if !m.IsRelevantStrict() || m.TitleMatches == 0 {
			continue
		}
		var coverURL string
		if d.CoverID > 0 {
			coverURL = fmt.Sprintf("https://covers.openlibrary.org/b/id/%d-L.jpg", d.CoverID)
		}
		candidates = append(candidates, olCandidate{
			title:    title,
			author:   author,
			coverURL: coverURL,
			iaIDs:    d.IA,
			lang:     strings.Join(d.Language, ", "),
		})
		if len(candidates) >= c.maxResults {
			break
		}
	}
	if len(candidates) == 0 {
		return nil, nil
	}

	resolved := make([]domain.DigitalBook, len(candidates))
	metaTimeout := c.iaMetaTimeout
	if metaTimeout <= 0 {
		metaTimeout = 2500 * time.Millisecond
	}
	archBase := strings.TrimRight(c.archiveBaseURL, "/")
	var wg sync.WaitGroup
	for i, cand := range candidates {
		wg.Add(1)
		go func(idx int, cd olCandidate) {
			defer wg.Done()
			mCtx, cancel := context.WithTimeout(ctx, metaTimeout)
			defer cancel()

			maxTries := min(len(cd.iaIDs), 2)
			for j := 0; j < maxTries; j++ {
				iaID := strings.TrimSpace(cd.iaIDs[j])
				if iaID == "" {
					continue
				}
				pdfURL, epubURL, open := archive.FetchOpenFiles(mCtx, c.httpClient, archBase, iaID)
				if !open {
					continue
				}
				resolved[idx] = domain.DigitalBook{
					Source:    "openlibrary",
					Title:     cd.title,
					Author:    cd.author,
					CoverURL:  cd.coverURL,
					PDFURL:    pdfURL,
					EPUBURL:   epubURL,
					ReaderURL: archBase + "/details/" + url.PathEscape(iaID),
					Language:  cd.lang,
				}
				return
			}
		}(i, cand)
	}
	wg.Wait()

	books := make([]domain.DigitalBook, 0, len(resolved))
	for _, b := range resolved {
		if b.PDFURL != "" || b.EPUBURL != "" {
			books = append(books, b)
		}
	}
	return books, nil
}

func (c *Client) searchGutenberg(ctx context.Context, query string) ([]domain.DigitalBook, error) {
	base := strings.TrimRight(c.gutenbergURL, "/")
	u := fmt.Sprintf("%s/ebooks/search.opds/?query=%s", base, url.QueryEscape(query))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", storeutil.BotUserAgent)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer storeutil.DrainAndClose(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("gutenberg status %d", resp.StatusCode)
	}

	var feed opdsFeed
	if err := xml.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&feed); err != nil {
		return nil, fmt.Errorf("gutenberg decode: %w", err)
	}

	var books []domain.DigitalBook
	for _, entry := range feed.Entries {
		id := extractGutenbergID(entry.ID)
		if id == "" {
			for _, l := range entry.Links {
				if id = extractGutenbergID(l.Href); id != "" {
					break
				}
			}
		}
		if id == "" {
			continue
		}
		title := storeutil.CleanSpaces(entry.Title)
		author := storeutil.CleanSpaces(entry.Content)
		m := domain.ComputeMatch(query, title, author)
		if !m.IsRelevantStrict() || m.TitleMatches == 0 {
			continue
		}
		lang := domain.DetectBookLanguage(title, "")
		if lang == "" {
			lang = domain.LangEN
		}
		books = append(books, domain.DigitalBook{
			Source:    "gutenberg",
			Title:     title,
			Author:    author,
			EPUBURL:   fmt.Sprintf("%s/ebooks/%s.epub3.images", base, id),
			ReaderURL: fmt.Sprintf("%s/ebooks/%s.html.images", base, id),
			Language:  lang,
		})
		if len(books) >= c.maxResults {
			break
		}
	}
	return books, nil
}

func extractGutenbergID(raw string) string {
	m := reGutenbergID.FindStringSubmatch(raw)
	if len(m) < 2 {
		return ""
	}
	return m[1]
}
