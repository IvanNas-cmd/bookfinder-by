package bitrix

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"

	"github.com/PuerkitoBio/goquery"

	"github.com/IvanNas-cmd/bookfinder-by/internal/domain"
)

const userAgent = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0.0.0 Safari/537.36"

var (
	reElementID = regexp.MustCompile(`['"]ELEMENT_ID['"]\s*:\s*['"]?(\d+)['"]?`)
	reStoresArr = regexp.MustCompile(`['"]STORES['"]\s*:\s*\[([^\]]+)\]`)
	reDigits    = regexp.MustCompile(`\d+`)
)

// Client scrapes Belarusian Bitrix/Aspro bookstores (belkniga.by, bukvaeshka.by).
type Client struct {
	name       string
	baseURL    string
	httpClient *http.Client
	maxOffers  int
}

// NewClient creates a Bitrix bookstore client for the given source name and base URL.
func NewClient(name, baseURL string, httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	return &Client{
		name:       name,
		baseURL:    strings.TrimRight(baseURL, "/"),
		httpClient: httpClient,
		maxOffers:  3,
	}
}

// NewBelkniga returns a client configured for belkniga.by.
func NewBelkniga(httpClient *http.Client) *Client {
	return NewClient("belkniga", "https://belkniga.by", httpClient)
}

// NewBukvaeshka returns a client configured for bukvaeshka.by.
func NewBukvaeshka(httpClient *http.Client) *Client {
	return NewClient("bukvaeshka", "https://bukvaeshka.by", httpClient)
}

// Name returns the provider identifier.
func (c *Client) Name() string { return c.name }

type searchHit struct {
	title string
	url   string
	price string
}

// Search queries the bookstore catalog and fetches per-store physical availability.
func (c *Client) Search(ctx context.Context, query string) ([]domain.BookOffer, error) {
	searchURL := fmt.Sprintf("%s/catalog/?q=%s&s=%s", c.baseURL, url.QueryEscape(query), url.QueryEscape("Поиск"))
	body, err := c.get(ctx, searchURL)
	if err != nil {
		return nil, fmt.Errorf("%s search: %w", c.name, err)
	}

	hits, err := c.parseSearchHTML(body)
	if err != nil {
		return nil, fmt.Errorf("%s parse search: %w", c.name, err)
	}
	if len(hits) == 0 {
		return nil, nil
	}

	// Enrich top hits concurrently with per-store addresses and stock.
	offers := make([]domain.BookOffer, len(hits))
	var wg sync.WaitGroup
	for i, hit := range hits {
		wg.Add(1)
		go func(idx int, h searchHit) {
			defer wg.Done()
			offer := domain.BookOffer{
				Source:   c.name,
				Title:    h.title,
				PriceBYN: h.price,
				URL:      h.url,
			}
			details, err := c.fetchProductDetails(ctx, h.url)
			if err == nil {
				if offer.PriceBYN == "" && details.price != "" {
					offer.PriceBYN = details.price
				}
				offer.CoverURL = details.coverURL
				offer.Description = details.description
				offer.Stores = details.stores
			}
			offers[idx] = offer
		}(i, hit)
	}
	wg.Wait()

	return offers, nil
}

func (c *Client) parseSearchHTML(htmlStr string) ([]searchHit, error) {
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(htmlStr))
	if err != nil {
		return nil, err
	}

	seen := make(map[string]struct{})
	var hits []searchHit
	doc.Find(".item-title a[href]").EachWithBreak(func(_ int, a *goquery.Selection) bool {
		href, ok := a.Attr("href")
		if !ok || !strings.Contains(href, "/catalog/") {
			return true
		}
		fullURL := href
		if strings.HasPrefix(href, "/") {
			fullURL = c.baseURL + href
		}
		if _, dup := seen[fullURL]; dup {
			return true
		}
		title := cleanSpaces(a.Text())
		if title == "" {
			return true
		}
		seen[fullURL] = struct{}{}

		card := a.Closest(".catalog_item, .list_item, .item_block, .catalog_item_wrapp, .item")
		price := cleanSpaces(card.Find(".price_value").First().Text())

		hits = append(hits, searchHit{title: title, url: fullURL, price: price})
		return len(hits) < c.maxOffers
	})
	return hits, nil
}

type productDetails struct {
	price       string
	coverURL    string
	description string
	stores      []domain.StoreStock
}

func (c *Client) fetchProductDetails(ctx context.Context, productURL string) (productDetails, error) {
	prodHTML, err := c.get(ctx, productURL)
	if err != nil {
		return productDetails{}, err
	}

	doc, err := goquery.NewDocumentFromReader(strings.NewReader(prodHTML))
	if err != nil {
		return productDetails{}, err
	}

	details := productDetails{
		price:       cleanSpaces(doc.Find(".price_value").First().Text()),
		coverURL:    extractCoverURL(doc, c.baseURL),
		description: extractDescription(doc),
	}

	mID := reElementID.FindStringSubmatch(prodHTML)
	if len(mID) < 2 {
		return details, nil
	}
	elementID := mID[1]

	form := url.Values{}
	form.Set("ELEMENT_ID", elementID)
	form.Set("SHOW_EMPTY_STORE", "N")
	form.Add("FIELDS[]", "TITLE")
	form.Add("FIELDS[]", "ADDRESS")
	form.Add("FIELDS[]", "PHONE")
	form.Set("STORES_FILTER_ORDER", "SORT_ASC")
	form.Set("STORES_FILTER", "TITLE")
	form.Set("SITE_ID", "s1")
	form.Set("USE_STORES", "true")

	if mStores := reStoresArr.FindStringSubmatch(prodHTML); len(mStores) >= 2 {
		for _, sid := range reDigits.FindAllString(mStores[1], -1) {
			form.Add("STORES[]", sid)
		}
	}

	storesHTML, err := c.postForm(ctx, c.baseURL+"/ajax/productStoreAmount.php", form)
	if err != nil {
		return details, nil
	}

	details.stores, _ = parseStoresHTML(storesHTML)
	return details, nil
}

func extractCoverURL(doc *goquery.Document, baseURL string) string {
	// Prefer full-size product gallery image over og:image (which is often a tiny ~4KB thumbnail on Bitrix).
	var candidates []string
	doc.Find(`a.fancy[href], a.product-detail-gallery__link[href], .product-detail-gallery a[href]`).Each(func(_ int, a *goquery.Selection) {
		if href, ok := a.Attr("href"); ok && strings.Contains(href, "/upload/iblock/") {
			candidates = append(candidates, href)
		}
	})
	if og, ok := doc.Find(`meta[property="og:image"]`).First().Attr("content"); ok {
		candidates = append(candidates, og)
	}

	for _, raw := range candidates {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		if strings.HasPrefix(raw, "/") {
			raw = baseURL + raw
		}
		raw = strings.Replace(raw, ":443/", "/", 1)
		low := strings.ToLower(raw)
		if strings.Contains(low, "logo") || strings.Contains(low, "no_photo") {
			continue
		}
		return raw
	}
	return ""
}

func extractDescription(doc *goquery.Document) string {
	candidates := []string{
		cleanSpaces(doc.Find(`#desc [itemprop="description"]`).First().Text()),
		cleanSpaces(doc.Find(`div[itemprop="description"]`).First().Text()),
	}
	if ogDesc, ok := doc.Find(`meta[property="og:description"]`).First().Attr("content"); ok {
		candidates = append(candidates, cleanSpaces(ogDesc))
	}

	for _, text := range candidates {
		if len([]rune(text)) < 30 {
			continue
		}
		low := strings.ToLower(text)
		// Skip generic SEO store boilerplate instead of actual book synopsis.
		if strings.Contains(low, "купить книгу в интернет-магазине") || strings.Contains(low, "с доставкой почтой по беларуси") {
			continue
		}
		return text
	}
	return ""
}

func parseStoresHTML(htmlStr string) ([]domain.StoreStock, error) {
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(htmlStr))
	if err != nil {
		return nil, err
	}

	var out []domain.StoreStock
	seen := make(map[string]struct{})
	doc.Find(".stores_block").Each(func(_ int, s *goquery.Selection) {
		rawTitle := cleanSpaces(s.Find("a.title_stores").First().Text())
		if rawTitle == "" {
			return
		}
		if _, dup := seen[rawTitle]; dup {
			return
		}
		seen[rawTitle] = struct{}{}

		avail := cleanSpaces(s.Find(".item-stock .value").First().Text())
		lowAvail := strings.ToLower(avail)
		inStock := avail == "" || (!strings.Contains(lowAvail, "нет в наличии") && !strings.Contains(lowAvail, "отсутствует"))

		city := detectCity(rawTitle)
		out = append(out, domain.StoreStock{
			StoreName:    rawTitle,
			City:         city,
			Address:      rawTitle,
			Availability: avail,
			InStock:      inStock,
		})
	})
	return out, nil
}

func detectCity(raw string) string {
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

func (c *Client) get(ctx context.Context, targetURL string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept-Language", "ru-RU,ru;q=0.9,en;q=0.8")

	resp, err := c.httpClient.Do(req)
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

func (c *Client) postForm(ctx context.Context, targetURL string, form url.Values) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("X-Requested-With", "XMLHttpRequest")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=UTF-8")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("unexpected status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func cleanSpaces(s string) string {
	return strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
}
