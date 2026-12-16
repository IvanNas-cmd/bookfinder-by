package storeutil

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strings"

	"github.com/IvanNas-cmd/bookfinder-by/internal/domain"
)

const DefaultUserAgent = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0.0.0 Safari/537.36"

var rePrice = regexp.MustCompile(`\d+(?:[.,]\d{1,2})?`)

// SearchHit holds a raw bookstore search hit before fetching the product detail page.
type SearchHit struct {
	Title string
	URL   string
	Price string
}

// GetHTML fetches a UTF-8 HTML page with browser-like headers and a strict 4 MiB body limit.
func GetHTML(ctx context.Context, client *http.Client, targetURL string) (string, error) {
	if client == nil {
		client = http.DefaultClient
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", DefaultUserAgent)
	req.Header.Set("Accept-Language", "ru-RU,ru;q=0.9,en;q=0.8")

	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("unexpected status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// CleanSpaces collapses runs of whitespace into single spaces.
func CleanSpaces(s string) string {
	return strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
}

// NormalizePrice extracts the numeric price (e.g. "46.45") from store text.
func NormalizePrice(raw string) string {
	cleaned := strings.ReplaceAll(CleanSpaces(raw), " ", "")
	m := rePrice.FindString(cleaned)
	if m == "" {
		return ""
	}
	return strings.ReplaceAll(m, ",", ".")
}

// DetectCity infers a Belarusian regional center from a store address string.
func DetectCity(raw string) string {
	low := strings.ToLower(raw)
	switch {
	case strings.Contains(low, "минск") || strings.Contains(low, "мінск"):
		return "Минск"
	case strings.Contains(low, "брест"):
		return "Брест"
	case strings.Contains(low, "гродн"):
		return "Гродно"
	case strings.Contains(low, "гомел"):
		return "Гомель"
	case strings.Contains(low, "витебск") || strings.Contains(low, "віцебск"):
		return "Витебск"
	case strings.Contains(low, "могил") || strings.Contains(low, "магіл"):
		return "Могилёв"
	default:
		return "Беларусь"
	}
}

// RankAndFilterHits filters out unrelated catalog noise and returns up to limit top matching hits.
func RankAndFilterHits(hits []SearchHit, query string, limit int) []SearchHit {
	type scoredHit struct {
		hit   SearchHit
		score int
	}
	var kept []scoredHit
	for _, h := range hits {
		m := domain.ComputeMatch(query, h.Title, "")
		if !m.IsRelevant() {
			continue
		}
		score := m.Score()
		// Boost original English books slightly when user searches in Latin script.
		if domain.QueryHasLatin(query) && domain.DetectBookLanguage(h.Title, "") == domain.LangEN {
			score += 4
		}
		kept = append(kept, scoredHit{hit: h, score: score})
	}
	sort.SliceStable(kept, func(i, j int) bool {
		return kept[i].score > kept[j].score
	})
	if limit > 0 && len(kept) > limit {
		kept = kept[:limit]
	}
	out := make([]SearchHit, len(kept))
	for i := range kept {
		out[i] = kept[i].hit
	}
	return out
}
