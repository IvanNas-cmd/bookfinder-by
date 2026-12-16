package wikisource

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/IvanNas-cmd/bookfinder-by/internal/domain"
	"github.com/IvanNas-cmd/bookfinder-by/internal/provider/storeutil"
)

const userAgent = "BookFinderBY/1.0 (https://github.com/IvanNas-cmd/bookfinder-by; educational Go bot)"

// Client searches Russian Wikisource (ru.wikisource.org) via MediaWiki API
// for legal public-domain Russian literature (online reading + PDF export).
type Client struct {
	baseURL    string
	httpClient *http.Client
	maxResults int
}

// NewClient creates a Russian Wikisource provider.
func NewClient(httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	return &Client{
		baseURL:    "https://ru.wikisource.org",
		httpClient: httpClient,
		maxResults: 2,
	}
}

// Name returns the provider identifier.
func (c *Client) Name() string { return "wikisource" }

type apiResponse struct {
	Query struct {
		Search []struct {
			Title string `json:"title"`
		} `json:"search"`
	} `json:"query"`
}

// Search queries ru.wikisource.org main namespace (ns=0) for public-domain works,
// filtering out encyclopedias, decrees, letters, and unrelated articles.
func (c *Client) Search(ctx context.Context, query string) ([]domain.DigitalBook, error) {
	u := fmt.Sprintf(
		"%s/w/api.php?action=query&list=search&srsearch=%s&srnamespace=0&srlimit=%d&format=json",
		c.baseURL, url.QueryEscape(query), 8,
	)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("wikisource search: %w", err)
	}
	defer storeutil.DrainAndClose(resp.Body)

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("wikisource status %d", resp.StatusCode)
	}

	var data apiResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&data); err != nil {
		return nil, fmt.Errorf("wikisource decode: %w", err)
	}

	var out []domain.DigitalBook
	for _, hit := range data.Query.Search {
		title := strings.TrimSpace(hit.Title)
		if !isRelevantWorkTitle(query, title) {
			continue
		}
		slug := strings.ReplaceAll(title, " ", "_")
		readerURL := fmt.Sprintf("%s/wiki/%s", c.baseURL, url.PathEscape(slug))
		pdfURL := fmt.Sprintf("%s/api/rest_v1/page/pdf/%s", c.baseURL, url.PathEscape(slug))

		out = append(out, domain.DigitalBook{
			Source:    "wikisource.ru",
			Title:     title,
			PDFURL:    pdfURL,
			ReaderURL: readerURL,
			Language:  "ru",
		})
		if len(out) >= c.maxResults {
			break
		}
	}
	return out, nil
}

func isRelevantWorkTitle(query, title string) bool {
	if title == "" || strings.Contains(title, "/") {
		return false
	}
	low := strings.ToLower(title)
	for _, noise := range []string{
		"эсбе/", "нэс/", "лентапедия/", "постановление ", "приказ ", "решение ",
		"письмо к ", "(журнал", "библиография", "список ",
	} {
		if strings.Contains(low, noise) {
			return false
		}
	}
	m := domain.ComputeMatch(query, title, "")
	return m.IsRelevant() && m.TitleMatches >= 1
}
