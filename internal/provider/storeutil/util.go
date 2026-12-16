package storeutil

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/IvanNas-cmd/bookfinder-by/internal/domain"
)

const (
	DefaultUserAgent = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0.0.0 Safari/537.36"
	BotUserAgent     = "BookFinderBY/1.0 (https://github.com/IvanNas-cmd/bookfinder-by; Go HTTP client)"
)

var (
	rePrice      = regexp.MustCompile(`\d+(?:[.,]\d{1,2})?`)
	retryBackoff = 250 * time.Millisecond
)

// NewHTTPClient creates an HTTP client with pooled keep-alive connections for concurrent provider requests.
func NewHTTPClient(timeout time.Duration) *http.Client {
	var tr *http.Transport
	if base, ok := http.DefaultTransport.(*http.Transport); ok && base != nil {
		tr = base.Clone()
	} else {
		tr = &http.Transport{}
	}
	tr.MaxIdleConns = 100
	tr.MaxIdleConnsPerHost = 10
	tr.IdleConnTimeout = 60 * time.Second
	return &http.Client{
		Timeout:   timeout,
		Transport: tr,
	}
}

// DrainAndClose drains a small tail from body to allow HTTP keep-alive reuse, then closes it.
func DrainAndClose(body io.ReadCloser) {
	if body == nil {
		return
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(body, 8<<10))
	_ = body.Close()
}

func isTransientStatus(code int) bool {
	return code == http.StatusBadGateway || code == http.StatusServiceUnavailable || code == http.StatusGatewayTimeout
}

// SearchHit holds a raw bookstore search hit before fetching the product detail page.
type SearchHit struct {
	Title string
	URL   string
	Price string
}

// GetHTML fetches a UTF-8 HTML page with browser-like headers, a single transient 502/503/504 retry, and a 4 MiB body limit.
func GetHTML(ctx context.Context, client *http.Client, targetURL string) (string, error) {
	if client == nil {
		client = http.DefaultClient
	}

	const maxAttempts = 2
	for attempt := 0; attempt < maxAttempts; attempt++ {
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

		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			data, readErr := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
			DrainAndClose(resp.Body)
			if readErr != nil {
				return "", readErr
			}
			return string(data), nil
		}

		statusErr := fmt.Errorf("unexpected status %d", resp.StatusCode)
		transient := isTransientStatus(resp.StatusCode)
		DrainAndClose(resp.Body)

		if !transient || attempt+1 >= maxAttempts {
			return "", statusErr
		}
		if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) < 2*time.Second {
			return "", statusErr
		}

		timer := time.NewTimer(retryBackoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return "", ctx.Err()
		case <-timer.C:
		}
	}
	return "", fmt.Errorf("unexpected retry termination")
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
