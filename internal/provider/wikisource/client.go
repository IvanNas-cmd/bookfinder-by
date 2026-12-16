package wikisource

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"

	"github.com/IvanNas-cmd/bookfinder-by/internal/domain"
	"github.com/IvanNas-cmd/bookfinder-by/internal/provider/storeutil"
)

const userAgent = "BookFinderBY/1.0 (https://github.com/IvanNas-cmd/bookfinder-by; educational Go bot)"

// Client searches Russian and English Wikisource via MediaWiki API
// for legal public-domain literature (online reading + full-book EPUB export via ws-export).
type Client struct {
	baseURL       string
	enBaseURL     string
	exportBaseURL string
	httpClient    *http.Client
	maxResults    int
}

// NewClient creates a Russian/English Wikisource provider.
func NewClient(httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	return &Client{
		baseURL:       "https://ru.wikisource.org",
		enBaseURL:     "https://en.wikisource.org",
		exportBaseURL: "https://ws-export.wmcloud.org",
		httpClient:    httpClient,
		maxResults:    2,
	}
}

// Name returns the provider identifier.
func (c *Client) Name() string { return "wikisource" }

type wikiCategory struct {
	Title string `json:"title"`
}

type wikiPage struct {
	Title      string         `json:"title"`
	Index      int            `json:"index"`
	Categories []wikiCategory `json:"categories"`
}

type apiResponse struct {
	Query struct {
		Pages map[string]wikiPage `json:"pages"`
	} `json:"query"`
}

// Search queries ru.wikisource.org or en.wikisource.org (ns=0) with categories,
// filtering out disambiguation pages, encyclopedias, decrees, and commentary,
// and promoting valid subchapter hits to their root full-work EPUB via ws-export.
func (c *Client) Search(ctx context.Context, query string) ([]domain.DigitalBook, error) {
	siteBase := c.baseURL
	lang := domain.LangRU
	source := "wikisource.ru"
	if domain.QueryHasLatin(query) && strings.TrimSpace(c.enBaseURL) != "" {
		siteBase = c.enBaseURL
		lang = domain.LangEN
		source = "wikisource.en"
	}
	siteBase = strings.TrimRight(siteBase, "/")

	u := fmt.Sprintf(
		"%s/w/api.php?action=query&generator=search&gsrsearch=%s&gsrnamespace=0&gsrlimit=%d&prop=categories&cllimit=20&format=json",
		siteBase, url.QueryEscape(query), 8,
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
	if len(data.Query.Pages) == 0 {
		return nil, nil
	}

	pages := make([]wikiPage, 0, len(data.Query.Pages))
	rejectedRoots := make(map[string]struct{})
	for _, p := range data.Query.Pages {
		title := strings.TrimSpace(p.Title)
		if title == "" {
			continue
		}
		if hasBlockedCategory(p.Categories) {
			rejectedRoots[title] = struct{}{}
		}
		pages = append(pages, p)
	}
	sort.SliceStable(pages, func(i, j int) bool {
		return pages[i].Index < pages[j].Index
	})

	exportBase := strings.TrimRight(c.exportBaseURL, "/")
	if exportBase == "" {
		exportBase = "https://ws-export.wmcloud.org"
	}

	var out []domain.DigitalBook
	seen := make(map[string]struct{})
	for _, p := range pages {
		title := strings.TrimSpace(p.Title)
		if _, bad := rejectedRoots[title]; bad || isBlockedTitle(title) {
			continue
		}
		if slash := strings.IndexByte(title, '/'); slash >= 0 {
			root := strings.TrimSpace(title[:slash])
			if root == "" {
				continue
			}
			if _, bad := rejectedRoots[root]; bad || isBlockedTitle(root) {
				continue
			}
			title = root
		}
		if _, dup := seen[title]; dup {
			continue
		}
		if !isRelevantWorkTitle(query, title) {
			continue
		}
		seen[title] = struct{}{}

		slug := strings.ReplaceAll(title, " ", "_")
		readerURL := fmt.Sprintf("%s/wiki/%s", siteBase, url.PathEscape(slug))
		epubURL := fmt.Sprintf("%s/?format=epub&lang=%s&page=%s", exportBase, lang, url.QueryEscape(slug))

		out = append(out, domain.DigitalBook{
			Source:    source,
			Title:     title,
			EPUBURL:   epubURL,
			ReaderURL: readerURL,
			Language:  lang,
		})
		if len(out) >= c.maxResults {
			break
		}
	}
	return out, nil
}

func hasBlockedCategory(cats []wikiCategory) bool {
	for _, c := range cats {
		low := strings.ToLower(c.Title)
		for _, marker := range []string{
			"многозначн", "неоднознач", "disambiguation",
			"газет", "newspapers", "периодик", "журнал",
		} {
			if strings.Contains(low, marker) {
				return true
			}
		}
	}
	return false
}

func isBlockedTitle(title string) bool {
	low := strings.ToLower(title)
	for _, noise := range []string{
		"эсбе/", "нэс/", "бсэ", "лентапедия/", "мэсбе/", "тсд/",
		"постановление ", "приказ ", "решение ", "указ ",
		"письмо к ", "о романе ", "из газеты ", "(журнал", "библиография", "список ",
	} {
		if strings.Contains(low, noise) {
			return true
		}
	}
	return false
}

func isRelevantWorkTitle(query, title string) bool {
	if title == "" || strings.Contains(title, "/") || isBlockedTitle(title) {
		return false
	}
	m := domain.ComputeMatch(query, title, "")
	return m.IsRelevantStrict() && m.TitleMatches >= 1
}
