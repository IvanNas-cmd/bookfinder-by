package archive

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

// Client searches Internet Archive (archive.org) for legal PDF/EPUB/online texts.
type Client struct {
	baseURL     string
	httpClient  *http.Client
	maxResults  int
	metaTimeout time.Duration
}

// NewClient creates an Internet Archive provider.
func NewClient(httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	return &Client{
		baseURL:     "https://archive.org",
		httpClient:  httpClient,
		maxResults:  3,
		metaTimeout: 3500 * time.Millisecond,
	}
}

// Name returns the provider identifier.
func (c *Client) Name() string { return "archive.org" }

type searchResponse struct {
	Response struct {
		Docs []struct {
			Identifier       string `json:"identifier"`
			Title            string `json:"title"`
			Creator          any    `json:"creator"`
			Language         any    `json:"language"`
			AccessRestricted any    `json:"access-restricted-item"`
		} `json:"docs"`
	} `json:"response"`
}

type metadataResponse struct {
	Metadata struct {
		AccessRestricted any `json:"access-restricted-item"`
	} `json:"metadata"`
	Files []struct {
		Name    string `json:"name"`
		Format  string `json:"format"`
		Private any    `json:"private"`
	} `json:"files"`
}

// Search queries Internet Archive for open-access books and resolves direct PDF/EPUB links.
func (c *Client) Search(ctx context.Context, query string) ([]domain.DigitalBook, error) {
	sanitized := sanitizeLuceneQuery(query)
	if sanitized == "" {
		return nil, nil
	}
	q := fmt.Sprintf(`title:(%s) AND mediatype:texts AND NOT access-restricted-item:true AND NOT collection:newspapers AND NOT collection:newsstand`, sanitized)
	u := fmt.Sprintf(
		"%s/advancedsearch.php?q=%s&fl[]=identifier,title,creator,language,access-restricted-item&sort[]=downloads+desc&rows=%d&output=json",
		c.baseURL, url.QueryEscape(q), 12,
	)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", storeutil.BotUserAgent)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("archive search: %w", err)
	}
	defer storeutil.DrainAndClose(resp.Body)

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("archive search status %d", resp.StatusCode)
	}

	var sr searchResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&sr); err != nil {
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
		if isTruthy(doc.AccessRestricted) {
			continue
		}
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
			mTimeout := c.metaTimeout
			if mTimeout <= 0 {
				mTimeout = 3500 * time.Millisecond
			}
			mCtx, cancel := context.WithTimeout(ctx, mTimeout)
			pdfURL, epubURL, open := FetchOpenFiles(mCtx, c.httpClient, c.baseURL, d.id)
			cancel()
			if !open {
				return
			}
			books[idx] = domain.DigitalBook{
				Source:    "archive.org",
				Title:     d.title,
				Author:    d.author,
				Language:  d.lang,
				PDFURL:    pdfURL,
				EPUBURL:   epubURL,
				ReaderURL: fmt.Sprintf("%s/details/%s", strings.TrimRight(c.baseURL, "/"), url.PathEscape(d.id)),
			}
		}(i, doc)
	}
	wg.Wait()

	out := make([]domain.DigitalBook, 0, len(books))
	for _, b := range books {
		if b.PDFURL != "" || b.EPUBURL != "" {
			out = append(out, b)
		}
	}
	return out, nil
}

func sanitizeLuceneQuery(q string) string {
	cleaned := strings.Map(func(r rune) rune {
		switch r {
		case '(', ')', '[', ']', '{', '}', '"', '\\':
			return ' '
		default:
			return r
		}
	}, q)
	return storeutil.CleanSpaces(cleaned)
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
	return m.IsRelevantStrict() && m.TitleMatches >= 1
}

// FetchOpenFiles resolves public, non-DRM PDF/EPUB download URLs for an Internet Archive identifier.
func FetchOpenFiles(ctx context.Context, httpClient *http.Client, baseURL, identifier string) (pdfURL, epubURL string, ok bool) {
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	base := strings.TrimRight(baseURL, "/")
	if base == "" {
		base = "https://archive.org"
	}
	u := fmt.Sprintf("%s/metadata/%s", base, url.PathEscape(identifier))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return "", "", false
	}
	req.Header.Set("User-Agent", storeutil.BotUserAgent)
	resp, err := httpClient.Do(req)
	if err != nil {
		return "", "", false
	}
	defer storeutil.DrainAndClose(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return "", "", false
	}

	var meta metadataResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&meta); err != nil {
		return "", "", false
	}
	if isTruthy(meta.Metadata.AccessRestricted) {
		return "", "", false
	}

	for _, f := range meta.Files {
		if isTruthy(f.Private) {
			continue
		}
		lowName := strings.ToLower(f.Name)
		lowFmt := strings.ToLower(f.Format)
		if strings.Contains(lowFmt, "encrypted") || strings.Contains(lowFmt, "lcp") || strings.Contains(lowFmt, "acs") ||
			strings.HasSuffix(lowName, "_encrypted.pdf") || strings.HasSuffix(lowName, "_lcp.epub") {
			continue
		}
		if pdfURL == "" && strings.HasSuffix(lowName, ".pdf") &&
			!strings.Contains(lowName, "_text.pdf") && !strings.Contains(lowName, "_bw.pdf") {
			pdfURL = fmt.Sprintf("%s/download/%s/%s", base, url.PathEscape(identifier), escapePathSegments(f.Name))
		}
		if epubURL == "" && strings.HasSuffix(lowName, ".epub") {
			epubURL = fmt.Sprintf("%s/download/%s/%s", base, url.PathEscape(identifier), escapePathSegments(f.Name))
		}
	}
	return pdfURL, epubURL, pdfURL != "" || epubURL != ""
}

func isTruthy(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case string:
		s := strings.ToLower(strings.TrimSpace(x))
		return s == "true" || s == "1" || s == "yes"
	default:
		return false
	}
}

func escapePathSegments(name string) string {
	parts := strings.Split(strings.TrimLeft(name, "/"), "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return strings.Join(parts, "/")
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
