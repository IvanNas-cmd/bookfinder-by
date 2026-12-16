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
	"time"

	"github.com/PuerkitoBio/goquery"

	"github.com/IvanNas-cmd/bookfinder-by/internal/domain"
	"github.com/IvanNas-cmd/bookfinder-by/internal/provider/storeutil"
)

var (
	reElementID = regexp.MustCompile(`['"]ELEMENT_ID['"]\s*:\s*['"]?(\d+)['"]?`)
	reStoresArr = regexp.MustCompile(`['"]STORES['"]\s*:\s*\[([^\]]+)\]`)
	reDigits    = regexp.MustCompile(`\d+`)
)

// Client scrapes Belarusian Bitrix/Aspro bookstores (belkniga.by, bukvaeshka.by).
type Client struct {
	name          string
	baseURL       string
	httpClient    *http.Client
	maxOffers     int
	detailTimeout time.Duration
}

// NewClient creates a Bitrix bookstore client for the given source name and base URL.
func NewClient(name, baseURL string, httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	return &Client{
		name:          name,
		baseURL:       strings.TrimRight(baseURL, "/"),
		httpClient:    httpClient,
		maxOffers:     3,
		detailTimeout: 5 * time.Second,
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

// Search queries the bookstore catalog, filters irrelevant hits before fetching details, and loads per-store stock.
func (c *Client) Search(ctx context.Context, query string) ([]domain.BookOffer, error) {
	searchURL := fmt.Sprintf("%s/catalog/?q=%s&s=%s", c.baseURL, url.QueryEscape(query), url.QueryEscape("Поиск"))
	body, err := storeutil.GetHTML(ctx, c.httpClient, searchURL)
	if err != nil {
		return nil, fmt.Errorf("%s search: %w", c.name, err)
	}

	rawHits, err := c.parseSearchHTML(body)
	if err != nil {
		return nil, fmt.Errorf("%s parse search: %w", c.name, err)
	}
	hits := storeutil.RankAndFilterHits(rawHits, query, c.maxOffers)
	if len(hits) == 0 {
		return nil, nil
	}

	offers := make([]domain.BookOffer, len(hits))
	var wg sync.WaitGroup
	for i, hit := range hits {
		wg.Add(1)
		go func(idx int, h storeutil.SearchHit) {
			defer wg.Done()
			offer := domain.BookOffer{
				Source:   c.name,
				Title:    h.Title,
				PriceBYN: h.Price,
				URL:      h.URL,
				Language: domain.DetectBookLanguage(h.Title, ""),
			}
			dTimeout := c.detailTimeout
			if dTimeout <= 0 {
				dTimeout = 5 * time.Second
			}
			dCtx, cancel := context.WithTimeout(ctx, dTimeout)
			details, err := c.fetchProductDetails(dCtx, h.URL)
			cancel()
			if err == nil {
				if offer.PriceBYN == "" && details.price != "" {
					offer.PriceBYN = details.price
				}
				if details.author != "" {
					offer.Author = details.author
				}
				offer.Language = domain.DetectBookLanguage(offer.Title, details.rawLang)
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

func (c *Client) parseSearchHTML(htmlStr string) ([]storeutil.SearchHit, error) {
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(htmlStr))
	if err != nil {
		return nil, err
	}

	seen := make(map[string]struct{})
	var hits []storeutil.SearchHit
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
		title := storeutil.CleanSpaces(a.Text())
		if title == "" {
			return true
		}
		seen[fullURL] = struct{}{}

		card := a.Closest(".catalog_item, .list_item, .item_block, .catalog_item_wrapp, .item")
		price := storeutil.NormalizePrice(card.Find(".price_value").First().Text())

		hits = append(hits, storeutil.SearchHit{Title: title, URL: fullURL, Price: price})
		return len(hits) < 12
	})
	return hits, nil
}

type productDetails struct {
	price       string
	author      string
	rawLang     string
	coverURL    string
	description string
	stores      []domain.StoreStock
}

func (c *Client) fetchProductDetails(ctx context.Context, productURL string) (productDetails, error) {
	prodHTML, err := storeutil.GetHTML(ctx, c.httpClient, productURL)
	if err != nil {
		return productDetails{}, err
	}

	doc, err := goquery.NewDocumentFromReader(strings.NewReader(prodHTML))
	if err != nil {
		return productDetails{}, err
	}

	author, rawLang := extractProperties(doc)
	details := productDetails{
		price:       storeutil.NormalizePrice(doc.Find(".price_value").First().Text()),
		author:      author,
		rawLang:     rawLang,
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

func extractProperties(doc *goquery.Document) (author, rawLang string) {
	assign := func(key, val string) {
		k := strings.ToLower(storeutil.CleanSpaces(key))
		v := storeutil.CleanSpaces(val)
		if v == "" {
			return
		}
		if strings.Contains(k, "автор") && author == "" {
			author = v
		}
		if strings.Contains(k, "язык") && rawLang == "" {
			rawLang = v
		}
	}

	doc.Find(".properties__item").Each(func(_ int, item *goquery.Selection) {
		assign(item.Find(".properties__title").First().Text(), item.Find(".properties__value").First().Text())
	})
	doc.Find(`table.props_list tr[itemprop="additionalProperty"]`).Each(func(_ int, tr *goquery.Selection) {
		assign(tr.Find(`[itemprop="name"]`).First().Text(), tr.Find(`[itemprop="value"]`).First().Text())
	})
	return author, rawLang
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
		storeutil.CleanSpaces(doc.Find(`#desc [itemprop="description"]`).First().Text()),
		storeutil.CleanSpaces(doc.Find(`div[itemprop="description"]`).First().Text()),
	}
	if ogDesc, ok := doc.Find(`meta[property="og:description"]`).First().Attr("content"); ok {
		candidates = append(candidates, storeutil.CleanSpaces(ogDesc))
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
		rawTitle := storeutil.CleanSpaces(s.Find("a.title_stores").First().Text())
		if rawTitle == "" {
			return
		}
		if _, dup := seen[rawTitle]; dup {
			return
		}
		seen[rawTitle] = struct{}{}

		avail := storeutil.CleanSpaces(s.Find(".item-stock .value").First().Text())
		lowAvail := strings.ToLower(avail)
		inStock := avail == "" || (!strings.Contains(lowAvail, "нет в наличии") && !strings.Contains(lowAvail, "отсутствует"))

		out = append(out, domain.StoreStock{
			StoreName:    rawTitle,
			City:         storeutil.DetectCity(rawTitle),
			Address:      rawTitle,
			Availability: avail,
			InStock:      inStock,
		})
	})
	return out, nil
}

func (c *Client) postForm(ctx context.Context, targetURL string, form url.Values) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", storeutil.DefaultUserAgent)
	req.Header.Set("X-Requested-With", "XMLHttpRequest")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=UTF-8")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer storeutil.DrainAndClose(resp.Body)

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("unexpected status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return "", err
	}
	return string(data), nil
}
