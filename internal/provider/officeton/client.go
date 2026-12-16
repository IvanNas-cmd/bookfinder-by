package officeton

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

// Client searches Officeton Market (officetonmarket.by) for books — including English originals — and Minsk store stock.
type Client struct {
	baseURL       string
	httpClient    *http.Client
	maxOffers     int
	detailTimeout time.Duration
}

// NewClient creates an Officeton Market provider.
func NewClient(httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	return &Client{
		baseURL:       "https://officetonmarket.by",
		httpClient:    httpClient,
		maxOffers:     3,
		detailTimeout: 5 * time.Second,
	}
}

// Name returns the provider identifier.
func (c *Client) Name() string { return "officeton" }

// Search queries officetonmarket.by, filters to books only, ranks hits, and fetches Minsk store availability.
func (c *Client) Search(ctx context.Context, query string) ([]domain.BookOffer, error) {
	searchURL := fmt.Sprintf("%s/search/?q=%s", c.baseURL, url.QueryEscape(query))
	body, err := storeutil.GetHTML(ctx, c.httpClient, searchURL)
	if err != nil {
		return nil, fmt.Errorf("officeton search: %w", err)
	}

	rawHits, err := c.parseSearchHTML(body)
	if err != nil {
		return nil, fmt.Errorf("officeton parse search: %w", err)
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

func (c *Client) parseSearchHTML(htmlStr string) ([]storeutil.SearchHit, error) {
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(htmlStr))
	if err != nil {
		return nil, err
	}

	seen := make(map[string]struct{})
	var hits []storeutil.SearchHit
	doc.Find(`a[href*="/articul/"]`).EachWithBreak(func(_ int, a *goquery.Selection) bool {
		href, ok := a.Attr("href")
		if !ok {
			return true
		}
		if !isBookLink(href) {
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
			if alt, ok := a.Find("img").First().Attr("alt"); ok {
				title = storeutil.CleanSpaces(alt)
			}
		}
		if title == "" || !isLikelyBookTitle(title) {
			return true
		}
		seen[fullURL] = struct{}{}

		card := a.Closest(".prod-item, .catalog-item, .product-item, .js-catalog-item")
		price := storeutil.NormalizePrice(card.Find(".price-item__val_new, .price-item__val").First().Text())
		hits = append(hits, storeutil.SearchHit{Title: title, URL: fullURL, Price: price})
		return len(hits) < 12
	})
	return hits, nil
}

func isBookLink(href string) bool {
	low := strings.ToLower(href)
	return strings.Contains(low, "/articul/kniga") || strings.Contains(low, "/articul/komplekt-na-angliyskom")
}

func isLikelyBookTitle(title string) bool {
	low := strings.ToLower(title)
	for _, nonBook := range []string{"кружка", "значок", "тетрадь", "блокнот", "закладка", "стикер", "пазл", "календарь"} {
		if strings.Contains(low, nonBook) {
			return false
		}
	}
	return true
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

	h1Clone := doc.Find("h1").First().Clone()
	h1Clone.Find(".city-title__text").Remove()

	details := productDetails{
		title:       storeutil.CleanSpaces(h1Clone.Text()),
		price:       storeutil.NormalizePrice(doc.Find(".price-item__val_new").First().Text()),
		description: storeutil.CleanSpaces(doc.Find("#prod-tab-description .wrap-text").First().Text()),
	}
	if ogImg, ok := doc.Find(`meta[property="og:image"]`).First().Attr("content"); ok {
		ogImg = strings.TrimSpace(ogImg)
		if strings.HasPrefix(ogImg, "/") {
			ogImg = c.baseURL + ogImg
		}
		if ogImg != "" && !strings.Contains(strings.ToLower(ogImg), "no_photo") {
			details.coverURL = ogImg
		}
	}

	doc.Find(`#prod-tab-props tr[itemprop="additionalProperty"]`).Each(func(_ int, tr *goquery.Selection) {
		key := strings.ToLower(storeutil.CleanSpaces(tr.Find(`[itemprop="name"]`).First().Text()))
		val := storeutil.CleanSpaces(tr.Find(`[itemprop="value"]`).First().Text())
		switch key {
		case "автор":
			details.author = val
		case "язык":
			details.rawLang = val
		}
	})

	doc.Find(`#prod-tab-stores tbody tr`).Each(func(_ int, tr *goquery.Selection) {
		tds := tr.Find("td")
		if tds.Length() < 3 {
			return
		}
		name := storeutil.CleanSpaces(tds.Eq(0).Text())
		addrSel := tds.Eq(1).Clone()
		addrSel.Find(".tab-stores__time").Remove()
		addr := storeutil.CleanSpaces(addrSel.Text())
		avail := storeutil.CleanSpaces(tds.Eq(2).Text())
		if name == "" && addr == "" {
			return
		}
		lowAvail := strings.ToLower(avail)
		inStock := !tds.Eq(2).HasClass("unavailable2") && !strings.Contains(lowAvail, "нет в наличии")
		fullAddr := addr
		if fullAddr == "" {
			fullAddr = name
		}
		details.stores = append(details.stores, domain.StoreStock{
			StoreName:    name,
			City:         storeutil.DetectCity(name + " " + fullAddr),
			Address:      fullAddr,
			Availability: avail,
			InStock:      inStock,
		})
	})

	return details, nil
}
