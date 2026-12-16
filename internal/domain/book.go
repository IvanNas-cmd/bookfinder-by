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
	FallbackQuery string        `json:"fallback_query,omitempty"`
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
	MatchedTokens     int
	TotalTokens       int
	ExactPhrase       bool
	TitleMatches      int
	ExactMatches      int
	FuzzyMatches      int
	ExactTitleMatches int
}

// ComputeMatch measures how well title + author match query tokens (stem-aware and typo-tolerant).
func ComputeMatch(query, title, author string) MatchStats {
	tokens := SignificantWords(query)
	if len(tokens) == 0 {
		return MatchStats{}
	}
	lowTitle := normalizeText(title)
	lowCombined := normalizeText(title + " " + author)
	lowQuery := normalizeText(strings.TrimSpace(query))
	titleWords := extractWords(lowTitle)
	authorWords := extractWords(normalizeText(author))

	exact := len([]rune(lowQuery)) >= 3 && strings.Contains(lowTitle, lowQuery)
	matched := 0
	titleMatches := 0
	exactMatches := 0
	fuzzyMatches := 0
	exactTitleMatches := 0

	for _, tok := range tokens {
		stem := StemToken(tok)
		if strings.Contains(lowTitle, tok) || strings.Contains(lowTitle, stem) {
			titleMatches++
			exactTitleMatches++
			matched++
			exactMatches++
			continue
		}
		if strings.Contains(lowCombined, tok) || strings.Contains(lowCombined, stem) {
			matched++
			exactMatches++
			continue
		}
		if fuzzyMatchesWord(tok, titleWords) {
			titleMatches++
			matched++
			fuzzyMatches++
			continue
		}
		if fuzzyMatchesWord(tok, authorWords) {
			matched++
			fuzzyMatches++
		}
	}
	return MatchStats{
		MatchedTokens:     matched,
		TotalTokens:       len(tokens),
		ExactPhrase:       exact,
		TitleMatches:      titleMatches,
		ExactMatches:      exactMatches,
		FuzzyMatches:      fuzzyMatches,
		ExactTitleMatches: exactTitleMatches,
	}
}

// IsRelevant reports whether a candidate matches the query closely enough for physical bookstore offers.
func (m MatchStats) IsRelevant() bool {
	if m.TotalTokens == 0 || m.ExactPhrase || m.MatchedTokens == m.TotalTokens {
		return true
	}
	if m.TotalTokens == 1 {
		return m.MatchedTokens == 1
	}
	if m.TotalTokens == 2 {
		return m.ExactTitleMatches >= 1
	}
	return m.MatchedTokens >= (m.TotalTokens+1)/2 && m.TitleMatches >= 1
}

// IsRelevantStrict enforces stronger token agreement for digital libraries and keyword fallback filtering.
func (m MatchStats) IsRelevantStrict() bool {
	if m.TotalTokens == 0 || m.ExactPhrase || m.MatchedTokens == m.TotalTokens {
		return true
	}
	if m.TotalTokens <= 2 {
		return false
	}
	return m.MatchedTokens >= (m.TotalTokens+1)/2 && m.TitleMatches >= 1
}

// Score returns a ranking integer for sorting offers and search hits.
func (m MatchStats) Score() int {
	score := m.TitleMatches*12 + m.MatchedTokens*6 + m.ExactMatches*4
	if m.ExactPhrase {
		score += 20
	}
	if m.TotalTokens > 0 && m.MatchedTokens == m.TotalTokens {
		score += 10
		if m.FuzzyMatches == 0 {
			score += 6
		}
	}
	return score
}

func extractWords(normalized string) []string {
	return strings.FieldsFunc(normalized, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}

func fuzzyMaxDistance(tok []rune) int {
	if len(tok) <= 4 {
		return 0
	}
	allDigits := true
	for _, r := range tok {
		if !unicode.IsDigit(r) {
			allDigits = false
			break
		}
	}
	if allDigits {
		return 0
	}
	if len(tok) <= 7 {
		return 1
	}
	return 2
}

func fuzzyMatchesWord(tok string, words []string) bool {
	tokRunes := []rune(tok)
	maxDist := fuzzyMaxDistance(tokRunes)
	if maxDist == 0 {
		return false
	}
	tokStem := []rune(StemToken(tok))
	requireFirstGuard := len(tokRunes) <= 7

	for _, w := range words {
		wRunes := []rune(w)
		if len(wRunes) < 4 {
			continue
		}
		if requireFirstGuard {
			sameFirst := tokRunes[0] == wRunes[0]
			swapFirst := len(wRunes) >= 2 && tokRunes[0] == wRunes[1] && tokRunes[1] == wRunes[0]
			if !sameFirst && !swapFirst {
				continue
			}
		}
		if damerauLevenshtein(tokRunes, wRunes, maxDist) <= maxDist {
			return true
		}
		if len(tokRunes) >= 6 && len(wRunes) >= 6 {
			wStem := []rune(StemToken(w))
			if damerauLevenshtein(tokStem, wStem, maxDist) <= maxDist {
				return true
			}
		}
	}
	return false
}

func damerauLevenshtein(a, b []rune, maxDist int) int {
	la, lb := len(a), len(b)
	diff := la - lb
	if diff < 0 {
		diff = -diff
	}
	if diff > maxDist {
		return maxDist + 1
	}
	if la == 0 {
		return lb
	}
	if lb == 0 {
		return la
	}

	prevPrev := make([]int, lb+1)
	prev := make([]int, lb+1)
	curr := make([]int, lb+1)
	for j := 0; j <= lb; j++ {
		prev[j] = j
	}
	for i := 1; i <= la; i++ {
		curr[0] = i
		rowMin := curr[0]
		for j := 1; j <= lb; j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			v := min(prev[j]+1, curr[j-1]+1, prev[j-1]+cost)
			if i > 1 && j > 1 && a[i-1] == b[j-2] && a[i-2] == b[j-1] {
				if tr := prevPrev[j-2] + 1; tr < v {
					v = tr
				}
			}
			curr[j] = v
			if v < rowMin {
				rowMin = v
			}
		}
		if rowMin > maxDist {
			return maxDist + 1
		}
		prevPrev, prev, curr = prev, curr, prevPrev
	}
	return prev[lb]
}

var translitMulti = []struct {
	lat string
	cyr string
}{
	{"shch", "щ"}, {"skiy", "ский"}, {"skii", "ский"}, {"sch", "щ"},
	{"sky", "ский"}, {"zh", "ж"}, {"kh", "х"}, {"ts", "ц"},
	{"ch", "ч"}, {"sh", "ш"}, {"yu", "ю"}, {"ju", "ю"},
	{"ya", "я"}, {"ja", "я"}, {"yo", "е"}, {"jo", "е"},
	{"ye", "е"}, {"ck", "к"}, {"oy", "ой"}, {"ey", "ей"},
	{"ay", "ай"}, {"iy", "ий"}, {"yy", "ый"}, {"uy", "уй"},
}

var translitSingle = map[byte]string{
	'a': "а", 'b': "б", 'c': "к", 'd': "д", 'e': "е", 'f': "ф",
	'g': "г", 'h': "х", 'i': "и", 'j': "й", 'k': "к", 'l': "л",
	'm': "м", 'n': "н", 'o': "о", 'p': "п", 'q': "к", 'r': "р",
	's': "с", 't': "т", 'u': "у", 'v': "в", 'w': "в", 'x': "кс",
	'y': "и", 'z': "з",
}

// TransliterateLatinToCyrillic maps Russian-in-Latin transliteration into lowercase Cyrillic.
func TransliterateLatinToCyrillic(s string) string {
	low := strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	b.Grow(len(low) * 2)

	for i := 0; i < len(low); {
		matched := false
		for _, pair := range translitMulti {
			if strings.HasPrefix(low[i:], pair.lat) {
				b.WriteString(pair.cyr)
				i += len(pair.lat)
				matched = true
				break
			}
		}
		if matched {
			continue
		}
		if cyr, ok := translitSingle[low[i]]; ok {
			b.WriteString(cyr)
			i++
			continue
		}
		r := rune(low[i])
		if low[i] >= 0x80 {
			for _, ru := range low[i:] {
				b.WriteRune(ru)
				i += len(string(ru))
				break
			}
			continue
		}
		b.WriteRune(r)
		i++
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

// LooksLikeRussianTranslit reports whether a Latin query appears to be a transliterated Russian title or author.
func LooksLikeRussianTranslit(s string) bool {
	if !QueryHasLatin(s) {
		return false
	}
	words := extractWords(normalizeText(s))
	for _, w := range words {
		if len([]rune(w)) < 3 {
			continue
		}
		for _, suffix := range []string{"sky", "skiy", "skii", "ovich", "evich", "ovna", "evna", "oy", "iy"} {
			if len(w) >= 5 && strings.HasSuffix(w, suffix) {
				return true
			}
		}
		if len(w) >= 5 && (strings.HasSuffix(w, "ov") || strings.HasSuffix(w, "ev")) {
			return true
		}
		if strings.Contains(w, "zh") || strings.Contains(w, "kh") || strings.Contains(w, "shch") ||
			strings.HasPrefix(w, "yu") || strings.Contains(w, "ya") ||
			strings.HasPrefix(w, "ts") || strings.Contains(w, "tsy") {
			return true
		}
		for _, root := range []string{
			"idiot", "margarita", "prestuplenie", "nakazanie", "voina", "voyna",
			"bulgakov", "dostoevsk", "tolsto", "pushkin", "gogol", "chekhov",
		} {
			if strings.Contains(w, root) {
				return true
			}
		}
	}
	return false
}

// BuildFallbackQuery builds a relaxed fallback query when the strict initial store search returns 0 offers.
// When matchWithFallback is true, results should be scored against the fallback query (transliterated Cyrillic);
// otherwise they should be strictly filtered against the original query (keyword relaxation).
func BuildFallbackQuery(query string) (fallback string, matchWithFallback bool) {
	words := SignificantWords(query)
	if len(words) == 0 {
		return "", false
	}
	normOrig := normalizeText(strings.Join(strings.Fields(strings.TrimSpace(query)), " "))
	if LooksLikeRussianTranslit(query) {
		tr := TransliterateLatinToCyrillic(query)
		if tr != "" && tr != normOrig {
			return tr, true
		}
	}
	if len(words) >= 2 {
		best := ""
		for _, w := range words {
			if len([]rune(w)) >= 4 {
				best = w
				break
			}
		}
		if best == "" {
			for _, w := range words {
				if len([]rune(w)) > len([]rune(best)) {
					best = w
				}
			}
		}
		if best != "" && best != normOrig {
			return best, false
		}
	}
	return "", false
}
