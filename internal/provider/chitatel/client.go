package chitatel

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/PuerkitoBio/goquery"

	"github.com/IvanNas-cmd/bookfinder-by/internal/domain"
	"github.com/IvanNas-cmd/bookfinder-by/internal/provider/storeutil"
)

// Client searches Chitatel.by (Minsk bookstore with large English original & Russian selection).
type Client struct {
	baseURL       string
	httpClient    *http.Client
	maxOffers     int
	detailTimeout time.Duration
}

// NewClient creates a Chitatel.by provider.
func NewClient(httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	return &Client{
		baseURL:       "https://chitatel.by",
		httpClient:    httpClient,
		maxOffers:     3,
		detailTimeout: 5 * time.Second,
	}
}

// Name returns the provider identifier.
func (c *Client) Name() string { return "chitatel" }

// Search queries chitatel.by, ranks relevant books, and enriches covers, language, author, and Minsk pickup status.
func (c *Client) Search(ctx context.Context, query string) ([]domain.BookOffer, error) {
	searchURL := fmt.Sprintf("%s/searchnew?query=%s", c.baseURL, url.QueryEscape(query))
	body, err := storeutil.GetHTML(ctx, c.httpClient, searchURL)
	if err != nil {
		return nil, fmt.Errorf("chitatel search: %w", err)
	}

	rawHits, err := c.parseSearchHTML(body)
	if err != nil {
		return nil, fmt.Errorf("chitatel parse search: %w", err)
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
				Source:   c.Name(),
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
				if details.title != "" {
					offer.Title = details.title
				}
				if details.author != "" {
					offer.Author = details.author
				}
				offer.Language = domain.DetectBookLanguage(offer.Title, details.rawLang)
				if details.price != "" {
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

func (c *Client) parseSearchHTML(htmlStr string) ([]storeutil.SearchHit, error) {
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(htmlStr))
	if err != nil {
		return nil, err
	}

	seen := make(map[string]struct{})
	var hits []storeutil.SearchHit
	doc.Find(`.col-product-item a[href*="/catalog/book/"]`).EachWithBreak(func(_ int, a *goquery.Selection) bool {
		href, ok := a.Attr("href")
		if !ok {
			return true
		}
		fullURL := href
		if strings.HasPrefix(href, "/") {
			fullURL = c.baseURL + href
		}
		title := storeutil.CleanSpaces(a.Text())
		if title == "" {
			return true
		}
		if _, dup := seen[fullURL]; dup {
			return true
		}
		seen[fullURL] = struct{}{}

		card := a.Closest(".col-product-item")
		priceSel := card.Find(".price").Not(".old").First()
		price := storeutil.NormalizePrice(priceSel.Text())
		hits = append(hits, storeutil.SearchHit{Title: title, URL: fullURL, Price: price})
		return len(hits) < 12
	})
	return hits, nil
}

type productDetails struct {
	title       string
	author      string
	rawLang     string
	price       string
	coverURL    string
	description string
	stores      []domain.StoreStock
}

func (c *Client) fetchProductDetails(ctx context.Context, productURL string) (productDetails, error) {
	htmlStr, err := storeutil.GetHTML(ctx, c.httpClient, productURL)
	if err != nil {
		return productDetails{}, err
	}
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(htmlStr))
	if err != nil {
		return productDetails{}, err
	}

	details := productDetails{
		title: storeutil.CleanSpaces(doc.Find("h1").First().Text()),
	}

	// Main offer price (excluding .price.old).
	doc.Find(".row-price .price").Not(".old").EachWithBreak(func(_ int, s *goquery.Selection) bool {
		if p := storeutil.NormalizePrice(s.Text()); p != "" {
			details.price = p
			return false
		}
		return true
	})

	if ogImg, ok := doc.Find(`meta[property="og:image"]`).First().Attr("content"); ok {
		ogImg = strings.TrimSpace(ogImg)
		if strings.HasPrefix(ogImg, "/") {
			ogImg = c.baseURL + ogImg
		}
		if ogImg != "" {
			details.coverURL = ogImg
		}
	}

	if ogDesc, ok := doc.Find(`meta[property="og:description"]`).First().Attr("content"); ok {
		desc := storeutil.CleanSpaces(ogDesc)
		low := strings.ToLower(desc)
		if len([]rune(desc)) >= 25 && !strings.Contains(low, "купить книгу в минске") && !strings.Contains(low, "isbn:") {
			details.description = desc
		}
	}

	doc.Find(".param-title").Each(func(_ int, pt *goquery.Selection) {
		key := strings.ToLower(storeutil.CleanSpaces(pt.Text()))
		val := storeutil.CleanSpaces(pt.Next().Text())
		switch key {
		case "автор":
			details.author = val
		case "язык":
			details.rawLang = val
		}
	})

	availHref, _ := doc.Find(`link[itemprop="availability"]`).First().Attr("href")
	inStock := strings.Contains(strings.ToLower(availHref), "instock")
	if inStock {
		details.stores = []domain.StoreStock{{
			StoreName:    "Читатель.by (самовывоз / доставка по Минску)",
			City:         "Минск",
			Address:      "г. Минск, ул. Сырокомли, 7-310 (Читатель.by)",
			Availability: "В наличии (доставка / самовывоз)",
			InStock:      true,
		}}
	}

	return details, nil
}
