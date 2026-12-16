package domain

import (
	"strings"
	"unicode"
)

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
	Source      string       `json:"source"` // "belkniga" | "bukvaeshka" | "officeton" | "chitatel"
	Title       string       `json:"title"`
	Author      string       `json:"author,omitempty"`
	Language    string       `json:"language,omitempty"` // "en" | "ru" | "bilingual" | ""
	PriceBYN    string       `json:"price_byn"`
	URL         string       `json:"url"`
	CoverURL    string       `json:"cover_url,omitempty"`
	Description string       `json:"description,omitempty"`
	Stores      []StoreStock `json:"stores"`
}

// DigitalBook represents a legal digital/PDF/EPUB edition from an open library.
type DigitalBook struct {
	Source    string `json:"source"` // "archive.org" | "openlibrary" | "gutendex" | "wikisource.ru"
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

// CityFilter and LangFilter constants for search and user preferences.
const (
	CityMinsk   = "minsk"
	CityBelarus = "belarus"

	LangAll       = "all"
	LangEN        = "en"
	LangRU        = "ru"
	LangBilingual = "bilingual"
)

// IsMinsk reports whether a store entry belongs to Minsk.
func (s StoreStock) IsMinsk() bool {
	low := strings.ToLower(s.City + " " + s.Address + " " + s.StoreName)
	return strings.Contains(low, "минск") || strings.Contains(low, "мінск")
}

// MinskStoresCount returns how many in-stock Minsk locations this offer has.
func (o BookOffer) MinskStoresCount() int {
	n := 0
	for _, s := range o.Stores {
		if s.InStock && s.IsMinsk() {
			n++
		}
	}
	return n
}

// IsOriginalEnglish reports whether the offer is strictly in English (excluding bilingual/parallel editions).
func (o BookOffer) IsOriginalEnglish() bool {
	return o.Language == LangEN
}

func normalizeText(s string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case 'ё':
			return 'е'
		case '\u2019', '\u2018', '`':
			return '\''
		default:
			return r
		}
	}, strings.ToLower(s))
}

// DetectBookLanguage infers normalized book language ("en", "ru", "bilingual", or "")
// from explicit metadata and title markers.
func DetectBookLanguage(title, rawLang string) string {
	lowTitle := normalizeText(title)
	lowRaw := normalizeText(rawLang)

	bilingualMarkers := []string{
		" = ", "билингв", "параллельн", "адаптир", "с переводом",
		"с комментарием", "лингвистический комментарий", "метод чтения",
		"ильи франка", "читаем в оригинале", "плавнпогружен",
	}
	for _, m := range bilingualMarkers {
		if strings.Contains(lowTitle, m) || strings.Contains(lowRaw, m) {
			return LangBilingual
		}
	}

	if strings.Contains(lowRaw, "англ") || strings.Contains(lowRaw, "english") || lowRaw == "en" || lowRaw == "eng" {
		return LangEN
	}
	if strings.Contains(lowRaw, "рус") || strings.Contains(lowRaw, "russian") || lowRaw == "ru" || lowRaw == "rus" {
		return LangRU
	}
	if strings.Contains(lowTitle, "на английском языке") {
		return LangEN
	}

	// Heuristic on title script when rawLang metadata is absent: strip common publisher prefixes.
	cleanTitle := lowTitle
	for _, prefix := range []string{"аст ", "exclusiveclassics", "exclusiveclass\\", "goldencollecti\\"} {
		cleanTitle = strings.ReplaceAll(cleanTitle, prefix, " ")
	}
	latin, cyrillic := 0, 0
	for _, r := range cleanTitle {
		if unicode.Is(unicode.Latin, r) {
			latin++
		} else if unicode.Is(unicode.Cyrillic, r) {
			cyrillic++
		}
	}
	if latin >= 4 && cyrillic == 0 {
		return LangEN
	}
	if cyrillic >= 3 {
		return LangRU
	}
	return ""
}

// QueryHasLatin reports whether the search query contains significant Latin letters.
func QueryHasLatin(q string) bool {
	latin := 0
	for _, r := range q {
		if unicode.Is(unicode.Latin, r) {
			latin++
		}
	}
	return latin >= 2
}

var queryStopWords = map[string]struct{}{
	"и": {}, "в": {}, "на": {}, "с": {}, "по": {}, "к": {}, "о": {}, "от": {}, "из": {}, "за": {}, "для": {},
	"the": {}, "and": {}, "of": {}, "in": {}, "on": {}, "to": {}, "a": {}, "an": {}, "for": {}, "with": {},
}

// SignificantWords splits a query into lowercase normalized search tokens, skipping stopwords.
func SignificantWords(s string) []string {
	raw := strings.Fields(normalizeText(s))
	out := make([]string, 0, len(raw))
	for _, w := range raw {
		w = strings.Trim(w, `.,!?:;«»"'()[]\/—-`)
		runes := []rune(w)
		if len(runes) < 2 {
			continue
		}
		if _, stop := queryStopWords[w]; stop {
			continue
		}
		// Keep 2-char words when query is short (e.g. "Go"), otherwise require digits or >=3 chars.
		allDigits := true
		for _, r := range runes {
			if !unicode.IsDigit(r) {
				allDigits = false
				break
			}
		}
		if !allDigits && len(raw) > 2 && len(runes) < 3 {
			continue
		}
		out = append(out, w)
	}
	return out
}

// StemToken returns a simple prefix stem for Russian/English inflections (e.g. "достоевского" -> "достоевск").
func StemToken(w string) string {
	r := []rune(w)
	if len(r) >= 7 {
		return string(r[:len(r)-2])
	}
	if len(r) >= 5 {
		return string(r[:len(r)-1])
	}
	return w
}

// MatchStats compares query tokens against a book's title and author.
type MatchStats struct {
	MatchedTokens int
	TotalTokens   int
	ExactPhrase   bool
	TitleMatches  int
}

// ComputeMatch measures how well title + author match query tokens (stem-aware for Russian cases).
func ComputeMatch(query, title, author string) MatchStats {
	tokens := SignificantWords(query)
	if len(tokens) == 0 {
		return MatchStats{}
	}
	lowTitle := normalizeText(title)
	lowCombined := normalizeText(title + " " + author)
	lowQuery := normalizeText(strings.TrimSpace(query))

	exact := len([]rune(lowQuery)) >= 3 && strings.Contains(lowTitle, lowQuery)
	matched := 0
	titleMatches := 0
	for _, tok := range tokens {
		stem := StemToken(tok)
		if strings.Contains(lowTitle, tok) || strings.Contains(lowTitle, stem) {
			titleMatches++
			matched++
			continue
		}
		if strings.Contains(lowCombined, tok) || strings.Contains(lowCombined, stem) {
			matched++
		}
	}
	return MatchStats{
		MatchedTokens: matched,
		TotalTokens:   len(tokens),
		ExactPhrase:   exact,
		TitleMatches:  titleMatches,
	}
}

// IsRelevant reports whether a candidate matches the query closely enough to avoid unrelated store/archive noise.
func (m MatchStats) IsRelevant() bool {
	if m.TotalTokens == 0 || m.ExactPhrase || m.MatchedTokens == m.TotalTokens {
		return true
	}
	if m.TotalTokens == 1 {
		return m.MatchedTokens == 1
	}
	if m.TotalTokens == 2 {
		return m.TitleMatches >= 1
	}
	return m.MatchedTokens >= (m.TotalTokens+1)/2 && m.TitleMatches >= 1
}

// Score returns a ranking integer for sorting offers and search hits.
func (m MatchStats) Score() int {
	score := m.TitleMatches*12 + m.MatchedTokens*6
	if m.ExactPhrase {
		score += 20
	}
	if m.TotalTokens > 0 && m.MatchedTokens == m.TotalTokens {
		score += 10
	}
	return score
}
