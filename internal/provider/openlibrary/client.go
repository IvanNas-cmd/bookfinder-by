package openlibrary

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/IvanNas-cmd/bookfinder-by/internal/domain"
	"github.com/IvanNas-cmd/bookfinder-by/internal/provider/storeutil"
)

// Client queries Open Library (metadata, covers, online reader) and Gutendex (Project Gutenberg EPUB/HTML).
type Client struct {
	openLibraryURL  string
	gutendexURL     string
	httpClient      *http.Client
	maxResults      int
	gutendexTimeout time.Duration
}

// NewClient creates a combined Open Library + Gutendex provider (both no-auth public APIs).
func NewClient(httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	return &Client{
		openLibraryURL:  "https://openlibrary.org",
		gutendexURL:     "https://gutendex.com",
		httpClient:      httpClient,
		maxResults:      3,
		gutendexTimeout: 4 * time.Second,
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
		Language    []string `json:"language"`
	} `json:"docs"`
}

type gutendexResponse struct {
	Results []struct {
		Title   string `json:"title"`
		Authors []struct {
			Name string `json:"name"`
		} `json:"authors"`
		Languages []string          `json:"languages"`
		Formats   map[string]string `json:"formats"`
	} `json:"results"`
}

// Search queries Open Library and Gutendex concurrently, bounding slow Gutendex responses.
func (c *Client) Search(ctx context.Context, query string) ([]domain.DigitalBook, error) {
	gTimeout := c.gutendexTimeout
	if gTimeout <= 0 {
		gTimeout = 4 * time.Second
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
		gBooks, gErr = c.searchGutendex(gCtx, query)
	}()
	wg.Wait()

	if olErr != nil && gErr != nil {
		return nil, fmt.Errorf("openlibrary & gutendex failed: %v; %v", olErr, gErr)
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
	u := fmt.Sprintf("%s/search.json?q=%s&limit=8", c.openLibraryURL, url.QueryEscape(query))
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

	var books []domain.DigitalBook
	for _, d := range data.Docs {
		// Only include books that actually have a readable/open-access version and match the query.
		if len(d.IA) == 0 && !d.PublicScanB {
			continue
		}
		title := strings.TrimSpace(d.Title)
		author := strings.Join(d.AuthorName, ", ")
		m := domain.ComputeMatch(query, title, author)
		if !m.IsRelevant() || m.TitleMatches == 0 {
			continue
		}
		var coverURL string
		if d.CoverID > 0 {
			coverURL = fmt.Sprintf("https://covers.openlibrary.org/b/id/%d-L.jpg", d.CoverID)
		}
		readerURL := c.openLibraryURL + d.Key
		if len(d.IA) > 0 {
			readerURL = "https://archive.org/details/" + url.PathEscape(d.IA[0])
		}
		books = append(books, domain.DigitalBook{
			Source:    "openlibrary",
			Title:     title,
			Author:    author,
			CoverURL:  coverURL,
			ReaderURL: readerURL,
			Language:  strings.Join(d.Language, ", "),
		})
	}
	return books, nil
}

func (c *Client) searchGutendex(ctx context.Context, query string) ([]domain.DigitalBook, error) {
	u := fmt.Sprintf("%s/books/?search=%s", c.gutendexURL, url.QueryEscape(query))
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
		return nil, fmt.Errorf("gutendex status %d", resp.StatusCode)
	}

	var data gutendexResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&data); err != nil {
		return nil, err
	}

	var books []domain.DigitalBook
	for _, r := range data.Results {
		var authors []string
		for _, a := range r.Authors {
			if a.Name != "" {
				authors = append(authors, a.Name)
			}
		}
		epub := r.Formats["application/epub+zip"]
		reader := r.Formats["text/html"]
		if reader == "" {
			reader = r.Formats["text/html; charset=utf-8"]
		}
		if epub == "" && reader == "" {
			continue
		}
		title := strings.TrimSpace(r.Title)
		author := strings.Join(authors, ", ")
		m := domain.ComputeMatch(query, title, author)
		if !m.IsRelevant() || m.TitleMatches == 0 {
			continue
		}
		books = append(books, domain.DigitalBook{
			Source:    "gutendex",
			Title:     title,
			Author:    author,
			EPUBURL:   epub,
			ReaderURL: reader,
			Language:  strings.Join(r.Languages, ", "),
		})
		if len(books) >= c.maxResults {
			break
		}
	}
	return books, nil
}
