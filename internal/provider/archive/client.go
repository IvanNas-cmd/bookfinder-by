package archive

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"github.com/IvanNas-cmd/bookfinder-by/internal/domain"
)

// Client searches Internet Archive (archive.org) for legal PDF/EPUB/online texts.
type Client struct {
	baseURL    string
	httpClient *http.Client
	maxResults int
}

// NewClient creates an Internet Archive provider.
func NewClient(httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	return &Client{
		baseURL:    "https://archive.org",
		httpClient: httpClient,
		maxResults: 3,
	}
}

// Name returns the provider identifier.
func (c *Client) Name() string { return "archive.org" }

type searchResponse struct {
	Response struct {
		Docs []struct {
			Identifier string `json:"identifier"`
			Title      string `json:"title"`
			Creator    any    `json:"creator"`
			Language   any    `json:"language"`
		} `json:"docs"`
	} `json:"response"`
}

type metadataResponse struct {
	Files []struct {
		Name   string `json:"name"`
		Format string `json:"format"`
	} `json:"files"`
}

// Search queries Internet Archive for open-access books and resolves direct PDF/EPUB links.
func (c *Client) Search(ctx context.Context, query string) ([]domain.DigitalBook, error) {
	q := fmt.Sprintf(`title:(%s) AND mediatype:texts`, query)
	u := fmt.Sprintf(
		"%s/advancedsearch.php?q=%s&fl[]=identifier,title,creator,language&sort[]=downloads+desc&rows=%d&output=json",
		c.baseURL, url.QueryEscape(q), 8,
	)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("archive search: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("archive search status %d", resp.StatusCode)
	}

	var sr searchResponse
	if err := json.NewDecoder(resp.Body).Decode(&sr); err != nil {
		return nil, fmt.Errorf("archive decode: %w", err)
	}
	if len(sr.Response.Docs) == 0 {
		return nil, nil
	}

	type archiveDoc struct {
		id     string
		title  string
		author string
		lang   string
	}
	var filtered []archiveDoc
	for _, doc := range sr.Response.Docs {
		title := strings.TrimSpace(doc.Title)
		author := stringifyField(doc.Creator)
		if !isRelevantArchiveBook(query, title, author) {
			continue
		}
		filtered = append(filtered, archiveDoc{
			id:     doc.Identifier,
			title:  title,
			author: author,
			lang:   stringifyField(doc.Language),
		})
		if len(filtered) >= c.maxResults {
			break
		}
	}
	if len(filtered) == 0 {
		return nil, nil
	}

	books := make([]domain.DigitalBook, len(filtered))
	var wg sync.WaitGroup
	for i, doc := range filtered {
		wg.Add(1)
		go func(idx int, d archiveDoc) {
			defer wg.Done()
			b := domain.DigitalBook{
				Source:    "archive.org",
				Title:     d.title,
				Author:    d.author,
				Language:  d.lang,
				ReaderURL: fmt.Sprintf("%s/details/%s", c.baseURL, url.PathEscape(d.id)),
			}
			pdfURL, epubURL := c.fetchDownloadFormats(ctx, d.id)
			b.PDFURL = pdfURL
			b.EPUBURL = epubURL
			books[idx] = b
		}(i, doc)
	}
	wg.Wait()

	return books, nil
}

func isRelevantArchiveBook(query, title, author string) bool {
	if title == "" {
		return false
	}
	low := strings.ToLower(title)
	for _, periodical := range []string{"financial times", "the times", "newspaper", "journal,"} {
		if strings.Contains(low, periodical) {
			return false
		}
	}
	m := domain.ComputeMatch(query, title, author)
	return m.IsRelevant() && m.TitleMatches >= 1
}

func (c *Client) fetchDownloadFormats(ctx context.Context, identifier string) (pdfURL, epubURL string) {
	u := fmt.Sprintf("%s/metadata/%s", c.baseURL, url.PathEscape(identifier))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return "", ""
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", ""
	}

	var meta metadataResponse
	if err := json.NewDecoder(resp.Body).Decode(&meta); err != nil {
		return "", ""
	}
	for _, f := range meta.Files {
		low := strings.ToLower(f.Name)
		if pdfURL == "" && strings.HasSuffix(low, ".pdf") && !strings.Contains(low, "_text.pdf") {
			pdfURL = fmt.Sprintf("%s/download/%s/%s", c.baseURL, url.PathEscape(identifier), url.PathEscape(f.Name))
		}
		if epubURL == "" && strings.HasSuffix(low, ".epub") {
			epubURL = fmt.Sprintf("%s/download/%s/%s", c.baseURL, url.PathEscape(identifier), url.PathEscape(f.Name))
		}
	}
	return pdfURL, epubURL
}

func stringifyField(v any) string {
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x)
	case []any:
		var parts []string
		for _, item := range x {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				parts = append(parts, strings.TrimSpace(s))
			}
		}
		return strings.Join(parts, ", ")
	default:
		return ""
	}
}
