package domain

import "strings"

// StoreStock represents physical availability of a book in a specific store.
type StoreStock struct {
	StoreName    string `json:"store_name"`
	City         string `json:"city"`
	Address      string `json:"address"`
	Availability string `json:"availability"` // e.g. "В наличии (2)", "Достаточно"
	InStock      bool   `json:"in_stock"`
}

// BookOffer represents a physical book listing from a Belarusian bookstore.
type BookOffer struct {
	Source      string       `json:"source"` // "belkniga" | "bukvaeshka"
	Title       string       `json:"title"`
	PriceBYN    string       `json:"price_byn"`
	URL         string       `json:"url"`
	CoverURL    string       `json:"cover_url,omitempty"`
	Description string       `json:"description,omitempty"`
	Stores      []StoreStock `json:"stores"`
}

// DigitalBook represents a legal digital/PDF/EPUB edition from an open library.
type DigitalBook struct {
	Source    string `json:"source"` // "archive.org" | "openlibrary" | "gutendex"
	Title     string `json:"title"`
	Author    string `json:"author"`
	CoverURL  string `json:"cover_url,omitempty"`
	PDFURL    string `json:"pdf_url,omitempty"`
	EPUBURL   string `json:"epub_url,omitempty"`
	ReaderURL string `json:"reader_url,omitempty"`
	Language  string `json:"language,omitempty"`
}

// SearchResult aggregates physical bookstore offers and legal digital editions.
type SearchResult struct {
	Query         string        `json:"query"`
	Offers        []BookOffer   `json:"offers"`
	Digital       []DigitalBook `json:"digital"`
	FailedSources []string      `json:"failed_sources,omitempty"`
	FromCache     bool          `json:"from_cache"`
}

// FavoriteBook represents a book saved by a Telegram user.
type FavoriteBook struct {
	ID    int64  `json:"id"`
	Title string `json:"title"`
	URL   string `json:"url"`
}

// CityFilter constants for store filtering.
const (
	CityMinsk   = "minsk"
	CityBelarus = "belarus"
)

// IsMinsk reports whether a store entry belongs to Minsk.
func (s StoreStock) IsMinsk() bool {
	low := strings.ToLower(s.City + " " + s.Address + " " + s.StoreName)
	return strings.Contains(low, "минск") || strings.Contains(low, "мінск")
}
