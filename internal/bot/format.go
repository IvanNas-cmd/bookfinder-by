package bot

import (
	"fmt"
	"html"
	"math"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"

	"github.com/IvanNas-cmd/bookfinder-by/internal/domain"
)

// ValidateQuery cleans control characters and verifies the query is a usable book search string.
func ValidateQuery(raw string) (string, string) {
	cleaned := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, raw)
	cleaned = strings.Join(strings.Fields(strings.TrimSpace(cleaned)), " ")

	runes := []rune(cleaned)
	if len(runes) < 2 {
		return "", "Слишком короткий запрос — введи хотя бы 2 символа (название книги или автора)."
	}
	if len(runes) > 120 {
		return "", "Слишком длинный запрос (максимум 120 символов). Укажи короче название книги или автора."
	}
	hasAlphaNum := false
	for _, r := range runes {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			hasAlphaNum = true
			break
		}
	}
	if !hasAlphaNum {
		return "", "Запрос должен содержать буквы или цифры (название книги или автора)."
	}
	return cleaned, ""
}

// IndexedOffer binds an offer to its original index in SearchResult.Offers.
type IndexedOffer struct {
	Index int
	Offer domain.BookOffer
}

// IndexedDigital binds a digital book to its original index in SearchResult.Digital.
type IndexedDigital struct {
	Index int
	Book  domain.DigitalBook
}

// FilterResultByLang applies language filtering (all vs English originals) while preserving original slice indices.
func FilterResultByLang(res domain.SearchResult, langFilter string) ([]IndexedOffer, []IndexedDigital) {
	var offers []IndexedOffer
	for i, o := range res.Offers {
		if langFilter == domain.LangEN && !o.IsOriginalEnglish() {
			continue
		}
		offers = append(offers, IndexedOffer{Index: i, Offer: o})
	}
	var digitals []IndexedDigital
	for i, d := range res.Digital {
		if langFilter == domain.LangEN && !isEnglishDigital(d.Language) {
			continue
		}
		digitals = append(digitals, IndexedDigital{Index: i, Book: d})
	}
	return offers, digitals
}

func isEnglishDigital(rawLang string) bool {
	tokens := strings.FieldsFunc(strings.ToLower(rawLang), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	for _, tok := range tokens {
		switch tok {
		case "en", "eng", "english":
			return true
		}
	}
	return false
}

const (
	TabOffers  = "o"
	TabDigital = "d"

	SortRelevance = "r"
	SortPrice     = "p"
)

func normalizeSortBy(sortBy string) string {
	if sortBy == SortPrice {
		return SortPrice
	}
	return SortRelevance
}

func parseOfferPrice(raw string) (float64, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, false
	}
	s = strings.ReplaceAll(s, "\u00a0", "")
	s = strings.ReplaceAll(s, " ", "")
	s = strings.ReplaceAll(s, ",", ".")
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 {
		return 0, false
	}
	return v, true
}

// SortOffers orders indexed offers by relevance (default) or ascending price (>0 first, missing/<=0 last).
func SortOffers(offers []IndexedOffer, sortBy string) []IndexedOffer {
	if normalizeSortBy(sortBy) != SortPrice || len(offers) < 2 {
		return offers
	}
	out := make([]IndexedOffer, len(offers))
	copy(out, offers)
	sort.SliceStable(out, func(i, j int) bool {
		pi, okI := parseOfferPrice(out[i].Offer.PriceBYN)
		pj, okJ := parseOfferPrice(out[j].Offer.PriceBYN)
		if okI && okJ {
			return pi < pj
		}
		if okI != okJ {
			return okI
		}
		return false
	})
	return out
}

func sanitizeEPUBFilename(title string) string {
	name := cleanDisplayTitle(title)
	if strings.HasSuffix(strings.ToLower(name), ".epub") {
		name = strings.TrimSpace(name[:len(name)-len(".epub")])
	}
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		switch r {
		case '/', '\\', ':', '*', '?', '"', '<', '>', '|':
			return ' '
		default:
			return r
		}
	}, name)
	name = strings.Join(strings.Fields(name), " ")
	name = strings.Trim(name, ". ")
	if runes := []rune(name); len(runes) > 60 {
		name = strings.TrimSpace(string(runes[:60]))
		name = strings.Trim(name, ". ")
	}
	if name == "" {
		name = "book"
	}
	return name + ".epub"
}

// DefaultSearchTab selects "Магазины" unless only free digital editions matched.
func DefaultSearchTab(res domain.SearchResult, langFilter string) string {
	offers, digitals := FilterResultByLang(res, langFilter)
	if len(offers) == 0 && len(digitals) > 0 {
		return TabDigital
	}
	return TabOffers
}

func normalizeSearchTab(tab string, offerCount, digitalCount int) string {
	if tab != TabDigital {
		tab = TabOffers
	}
	if tab == TabOffers && offerCount == 0 && digitalCount > 0 {
		return TabDigital
	}
	if tab == TabDigital && digitalCount == 0 && offerCount > 0 {
		return TabOffers
	}
	return tab
}

// cleanDisplayTitle removes bookstore SEO boilerplate ("Книга ...", "... купить в Минске")
// while keeping legitimate titles like "Книга джунглей" or "Книга перемен" intact.
func cleanDisplayTitle(raw string) string {
	s := normalizeSpace(raw)
	if s == "" {
		return strings.TrimSpace(raw)
	}

	low := strings.ToLower(s)
	for _, marker := range []string{
		" — купить в ",
		" - купить в ",
		" купить в минске",
		" с доставкой по беларуси",
		" | chitatel.by",
		" | читать онлайн",
	} {
		if idx := strings.Index(low, marker); idx > 3 {
			s = strings.TrimSpace(s[:idx])
			low = strings.ToLower(s)
		}
	}

	for {
		stripped := false
		for _, prefix := range []string{
			"книга на английском языке ",
			"книга на русском языке ",
			"книга на белорусском языке ",
			"печатная книга ",
			"электронная книга ",
			"аудиокнига ",
			"книжное издание ",
			"купить книгу ",
			"книга: ",
			"книга — ",
			"книга - ",
			"книга – ",
			"товар: ",
		} {
			if strings.HasPrefix(low, prefix) {
				s = strings.TrimSpace(sliceAfterRunes(s, len([]rune(prefix))))
				low = strings.ToLower(s)
				stripped = true
				break
			}
		}
		if stripped {
			continue
		}
		if strings.HasPrefix(low, "книга ") {
			rest := strings.TrimSpace(sliceAfterRunes(s, 6))
			if shouldStripKnigaPrefix(rest) {
				s = rest
				low = strings.ToLower(s)
				continue
			}
		}
		break
	}

	s = stripOuterQuotes(s)
	if s == "" {
		return strings.TrimSpace(raw)
	}
	return s
}

func shouldStripKnigaPrefix(rest string) bool {
	if len([]rune(rest)) < 2 {
		return false
	}
	low := strings.ToLower(rest)
	for _, keep := range []string{
		"о ", "об ", "про ", "для ", "без ", "в ", "во ", "из ", "на ", "под ", "с ", "и ",
		"джунгл", "перемен", "памят", "рекорд", "жизн", "мертв", "мёртв", "любв",
		"быти", "царств", "притч", "жалоб", "суде", "рецепт", "сказ", "стих",
		"снов", "чудес", "тайн", "мудрост", "всех", "нового",
	} {
		if strings.HasPrefix(low, keep) {
			return false
		}
	}
	return true
}

func stripOuterQuotes(s string) string {
	switch {
	case len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' && strings.Count(s, "\"") == 2:
		return strings.TrimSpace(s[1 : len(s)-1])
	case strings.HasPrefix(s, "«") && strings.HasSuffix(s, "»") && strings.Count(s, "«") == 1 && strings.Count(s, "»") == 1:
		s = strings.TrimPrefix(s, "«")
		s = strings.TrimSuffix(s, "»")
		return strings.TrimSpace(s)
	default:
		return s
	}
}

func sliceAfterRunes(s string, count int) string {
	seen := 0
	for idx := range s {
		if seen == count {
			return s[idx:]
		}
		seen++
	}
	return ""
}

func normalizeSpace(s string) string {
	return strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
}

func digitalFormatBadges(d domain.DigitalBook) string {
	var parts []string
	if d.PDFURL != "" {
		parts = append(parts, "PDF")
	}
	if d.EPUBURL != "" {
		parts = append(parts, "EPUB")
	}
	if d.ReaderURL != "" {
		if len(parts) == 0 {
			parts = append(parts, "Читать онлайн")
		} else {
			parts = append(parts, "Онлайн")
		}
	}
	return strings.Join(parts, ", ")
}

// FormatSearchList renders Step 1 using the default active tab.
func FormatSearchList(res domain.SearchResult, cityFilter, langFilter string) string {
	return FormatSearchListTab(res, cityFilter, langFilter, DefaultSearchTab(res, langFilter))
}

// FormatSearchListTab renders Step 1 for the active tab ("Магазины" or "Бесплатно") sorted by relevance.
func FormatSearchListTab(res domain.SearchResult, cityFilter, langFilter, tab string) string {
	return FormatSearchListView(res, cityFilter, langFilter, tab, SortRelevance)
}

// FormatSearchListView renders Step 1 for the active tab and sort order.
func FormatSearchListView(res domain.SearchResult, cityFilter, langFilter, tab, sortBy string) string {
	var b strings.Builder

	offers, digitals := FilterResultByLang(res, langFilter)
	sortBy = normalizeSortBy(sortBy)
	activeTab := ""
	if len(offers) > 0 || len(digitals) > 0 {
		activeTab = normalizeSearchTab(tab, len(offers), len(digitals))
	}

	fmt.Fprintf(&b, "<b>%s</b>\n", html.EscapeString(res.Query))
	if fb := strings.TrimSpace(res.FallbackQuery); fb != "" {
		fmt.Fprintf(&b, "<i>Показаны результаты для похожего запроса: «%s»</i>\n", html.EscapeString(fb))
	}
	fmt.Fprintf(&b, "<i>%s · %s</i>", cityLabel(cityFilter), langFilterLabel(langFilter))
	if len(offers) > 0 && activeTab == TabOffers && sortBy == SortPrice {
		b.WriteString(" · <i>сначала дешёвые</i>")
	}
	if res.FromCache {
		b.WriteString(" · <i>из кэша</i>")
	}
	b.WriteString("\n\n")

	if len(offers) == 0 && len(digitals) == 0 {
		if langFilter == domain.LangEN && (len(res.Offers) > 0 || len(res.Digital) > 0) {
			totalOther := len(res.Offers) + len(res.Digital)
			fmt.Fprintf(&b, "Книг <b>строго в оригинале (EN)</b> по этому запросу не нашлось.\nНа других языках найдено: <b>%d</b> — переключи на «Все языки» кнопкой ниже.", totalOther)
		} else if len(res.FailedSources) > 0 {
			b.WriteString("По этому запросу ничего не нашлось, но часть источников не ответила.\nПопробуй повторить поиск кнопкой ниже или уточнить название/автора.")
		} else {
			b.WriteString("Точных совпадений по этому названию не нашлось.\n")
			b.WriteString("Попробуй указать одно ключевое слово из названия или фамилию автора, например: <code>Идиот</code> или <code>Harry Potter</code>.")
			if langFilter == domain.LangEN {
				b.WriteString("\nСейчас включён фильтр «Только оригиналы (EN)» — его можно сбросить кнопкой ниже.")
			}
		}
		if warn := formatFailedSourcesWarning(res.FailedSources); warn != "" {
			b.WriteString("\n\n")
			b.WriteString(warn)
		}
		return b.String()
	}

	if activeTab == TabDigital {
		if len(offers) > 0 {
			fmt.Fprintf(&b, "<b>Бесплатно (%d)</b> · <i>Магазины: %d</i>\n\n", len(digitals), len(offers))
		} else {
			fmt.Fprintf(&b, "<b>Бесплатно (%d)</b>\n\n", len(digitals))
		}
		num := 0
		for _, id := range digitals {
			if num >= 6 {
				break
			}
			num++
			d := id.Book
			titleLine := html.EscapeString(truncateUTF16(cleanDisplayTitle(d.Title), 56))
			if isEnglishDigital(d.Language) {
				titleLine = "<code>EN</code> " + titleLine
			}
			authorPart := ""
			if d.Author != "" {
				authorPart = " — " + html.EscapeString(truncateUTF16(d.Author, 26))
			}
			meta := DigitalSourceLabel(d.Source)
			if badges := digitalFormatBadges(d); badges != "" {
				meta += " · " + badges
			}
			fmt.Fprintf(&b, "<b>%d.</b> %s%s\n    <i>%s</i>\n",
				num, titleLine, authorPart, html.EscapeString(meta),
			)
		}
		if len(digitals) > 6 {
			fmt.Fprintf(&b, "<i>Показаны 6 из %d изданий</i>\n", len(digitals))
		}
	} else {
		sortedOffers := SortOffers(offers, sortBy)
		if len(digitals) > 0 {
			fmt.Fprintf(&b, "<b>В магазинах (%d)</b> · <i>Бесплатно: %d</i>\n\n", len(sortedOffers), len(digitals))
		} else {
			fmt.Fprintf(&b, "<b>В магазинах (%d)</b>\n\n", len(sortedOffers))
		}
		num := 0
		for _, io := range sortedOffers {
			if num >= 6 {
				break
			}
			num++
			o := io.Offer
			tag := langTag(o.Language)
			titleLine := html.EscapeString(truncateUTF16(cleanDisplayTitle(o.Title), 58))
			if tag != "" {
				titleLine = fmt.Sprintf("<code>%s</code> %s", tag, titleLine)
			}
			authorPart := ""
			if o.Author != "" {
				authorPart = " — " + html.EscapeString(truncateUTF16(o.Author, 28))
			}
			pricePart := ""
			if o.PriceBYN != "" {
				pricePart = fmt.Sprintf(" · <b>%s BYN</b>", html.EscapeString(o.PriceBYN))
			}
			stockPart := offerStockSummary(o, cityFilter)
			fmt.Fprintf(&b, "<b>%d.</b> %s%s%s\n    <i>%s%s</i>\n",
				num, titleLine, authorPart, pricePart,
				html.EscapeString(SourceLabel(o.Source)), stockPart,
			)
		}
		if len(sortedOffers) > 6 {
			fmt.Fprintf(&b, "<i>Показаны 6 из %d изданий</i>\n", len(sortedOffers))
		}
	}

	b.WriteString("\nВыбери номер ниже для подробностей.")

	if warn := formatFailedSourcesWarning(res.FailedSources); warn != "" {
		b.WriteString("\n\n")
		b.WriteString(warn)
	}
	return b.String()
}

// FormatOfferCaption builds the caption for an offer's cover photo (fits Telegram's 1024 UTF-16 & rune limit).
func FormatOfferCaption(o domain.BookOffer) string {
	const limit = 1024
	titleLimit := 110
	authorLimit := 60
	descLimit := 280

	for {
		out := buildOfferCaption(o, titleLimit, authorLimit, descLimit)
		visLen := visibleUTF16Len(out)
		runeLen := len([]rune(out))
		if visLen <= limit && runeLen <= limit {
			return out
		}
		over := max(visLen, runeLen) - limit
		if descLimit > 0 {
			step := max(32, over+16)
			descLimit = max(0, descLimit-step)
			continue
		}
		if authorLimit > 20 {
			authorLimit = max(20, authorLimit-20)
			continue
		}
		if titleLimit > 20 {
			titleLimit = max(20, titleLimit-20)
			continue
		}
		return out
	}
}

func buildOfferCaption(o domain.BookOffer, titleLimit, authorLimit, descLimit int) string {
	var b strings.Builder
	if tag := langTag(o.Language); tag != "" {
		fmt.Fprintf(&b, "<code>%s</code> ", tag)
	}
	fmt.Fprintf(&b, "<b>%s</b>", html.EscapeString(truncateUTF16(cleanDisplayTitle(o.Title), titleLimit)))
	if o.Author != "" {
		fmt.Fprintf(&b, "\n%s", html.EscapeString(truncateUTF16(o.Author, authorLimit)))
	}
	meta := []string{html.EscapeString(SourceLabel(o.Source))}
	if o.Language == domain.LangEN || o.Language == domain.LangBilingual {
		if lbl := langTextLabel(o.Language); lbl != "" {
			meta = append(meta, html.EscapeString(lbl))
		}
	}
	if o.PriceBYN != "" {
		meta = append(meta, "<b>"+html.EscapeString(o.PriceBYN)+" BYN</b>")
	}
	fmt.Fprintf(&b, "\n%s", strings.Join(meta, " · "))

	if desc := normalizeSpace(o.Description); desc != "" && descLimit > 0 {
		fmt.Fprintf(&b, "\n\n%s", html.EscapeString(truncateUTF16(desc, descLimit)))
	}
	return b.String()
}

// FormatOfferDetail renders Step 2: availability and store addresses for ONE selected paper edition.
func FormatOfferDetail(o domain.BookOffer, cityFilter string, includeHeader bool, failedSources ...string) string {
	const maxVisible = 4096
	descLimit := 280
	for {
		out := buildOfferDetail(o, cityFilter, includeHeader, descLimit, failedSources...)
		if visibleUTF16Len(out) <= maxVisible || !includeHeader || descLimit <= 0 {
			return out
		}
		over := visibleUTF16Len(out) - maxVisible
		descLimit = max(0, descLimit-max(32, over+16))
	}
}

func buildOfferDetail(o domain.BookOffer, cityFilter string, includeHeader bool, descLimit int, failedSources ...string) string {
	var b strings.Builder
	if includeHeader {
		if tag := langTag(o.Language); tag != "" {
			fmt.Fprintf(&b, "<code>%s</code> ", tag)
		}
		fmt.Fprintf(&b, "<b>%s</b>\n", html.EscapeString(truncateUTF16(cleanDisplayTitle(o.Title), 110)))
		if o.Author != "" {
			fmt.Fprintf(&b, "%s\n", html.EscapeString(truncateUTF16(o.Author, 60)))
		}
		meta := []string{html.EscapeString(SourceLabel(o.Source))}
		if o.Language == domain.LangEN || o.Language == domain.LangBilingual {
			if lbl := langTextLabel(o.Language); lbl != "" {
				meta = append(meta, html.EscapeString(lbl))
			}
		}
		if o.PriceBYN != "" {
			meta = append(meta, "<b>"+html.EscapeString(o.PriceBYN)+" BYN</b>")
		}
		b.WriteString(strings.Join(meta, " · "))
		b.WriteString("\n")
		if desc := normalizeSpace(o.Description); desc != "" && descLimit > 0 {
			fmt.Fprintf(&b, "\n%s\n", html.EscapeString(truncateUTF16(desc, descLimit)))
		}
		b.WriteString("\n")
	}

	matchedStores, hasOtherCities := FilterOfferStores(o, cityFilter)
	switch {
	case len(matchedStores) > 0:
		if cityFilter == domain.CityMinsk {
			fmt.Fprintf(&b, "<b>Наличие в Минске (%d)</b>\n", len(matchedStores))
		} else {
			fmt.Fprintf(&b, "<b>Наличие по Беларуси (%d)</b>\n", len(matchedStores))
		}
		maxStores := 8
		for i, st := range matchedStores {
			if i >= maxStores {
				fmt.Fprintf(&b, "<i>и ещё %d маг.</i>\n", len(matchedStores)-maxStores)
				break
			}
			mapQuery := st.Address
			if st.City != "" && st.City != "Беларусь" {
				lowAddr := strings.ToLower(st.Address)
				lowCity := strings.ToLower(st.City)
				hasCity := strings.Contains(lowAddr, lowCity) || (st.City == "Минск" && strings.Contains(lowAddr, "мінск"))
				if !hasCity {
					mapQuery = st.City + ", " + st.Address
				}
			}
			mapURL := "https://yandex.by/maps/?text=" + url.QueryEscape(mapQuery)
			avail := ""
			if st.Availability != "" {
				avail = " (" + html.EscapeString(truncateUTF16(st.Availability, 40)) + ")"
			}
			fmt.Fprintf(&b, "• <a href=\"%s\">%s</a>%s\n",
				html.EscapeString(mapURL),
				html.EscapeString(truncateUTF16(st.Address, 85)),
				avail,
			)
		}
	case cityFilter == domain.CityMinsk && hasOtherCities:
		b.WriteString("<b>Наличие в Минске</b>\n<i>В Минске сейчас нет в наличии, но книга есть в других городах РБ (переключи регион ниже).</i>\n")
	default:
		b.WriteString("<b>Наличие в магазинах</b>\n<i>Точные остатки не указаны — проверь на сайте магазина.</i>\n")
	}

	if warn := formatFailedSourcesWarning(failedSources); warn != "" {
		b.WriteString("\n")
		b.WriteString(warn)
	}
	return b.String()
}

// FormatDigitalDetail renders Step 2 for a free digital edition; links appear as native URL buttons.
func FormatDigitalDetail(d domain.DigitalBook, failedSources ...string) string {
	var b strings.Builder
	if isEnglishDigital(d.Language) {
		b.WriteString("<code>EN</code> ")
	}
	fmt.Fprintf(&b, "<b>%s</b>\n", html.EscapeString(truncateUTF16(cleanDisplayTitle(d.Title), 110)))
	if d.Author != "" {
		fmt.Fprintf(&b, "%s\n", html.EscapeString(truncateUTF16(d.Author, 70)))
	}
	fmt.Fprintf(&b, "<i>%s</i>\n\n", html.EscapeString(DigitalSourceLabel(d.Source)))

	if d.PDFURL == "" && d.EPUBURL == "" && d.ReaderURL == "" {
		b.WriteString("Ссылки для этого издания сейчас недоступны.")
	} else {
		b.WriteString("Открытое издание для чтения и скачивания — выбери формат ниже.")
	}

	if warn := formatFailedSourcesWarning(failedSources); warn != "" {
		b.WriteString("\n\n")
		b.WriteString(warn)
	}
	return b.String()
}

// FormatFavoritesList renders saved favorites within Telegram's 4096 UTF-16 & rune limits
// and returns the slice of favorites actually included in the message.
func FormatFavoritesList(favs []domain.FavoriteBook) (string, []domain.FavoriteBook) {
	const header = "<b>Избранные книги:</b>\n\n"
	const maxLimit = 4096
	const footerReserve = 64

	var b strings.Builder
	b.WriteString(header)
	shown := make([]domain.FavoriteBook, 0, len(favs))
	for i, f := range favs {
		line := fmt.Sprintf("%d. <a href=\"%s\">%s</a>\n",
			i+1,
			html.EscapeString(f.URL),
			html.EscapeString(truncateUTF16(cleanDisplayTitle(f.Title), 75)),
		)
		candidate := b.String() + line
		reserve := 0
		if i < len(favs)-1 {
			reserve = footerReserve
		}
		if visibleUTF16Len(candidate)+reserve > maxLimit || len([]rune(candidate))+reserve > maxLimit {
			break
		}
		b.WriteString(line)
		shown = append(shown, f)
	}
	if len(shown) < len(favs) {
		fmt.Fprintf(&b, "\n<i>Показаны первые %d из %d.</i>", len(shown), len(favs))
	}
	return b.String(), shown
}

// FormatSearchResult formats standalone results with direct links for Telegram Inline Mode.
func FormatSearchResult(res domain.SearchResult, cityFilter string) string {
	if len(res.Offers) == 0 && len(res.Digital) == 0 {
		return FormatSearchList(res, cityFilter, domain.LangAll)
	}

	var b strings.Builder
	fmt.Fprintf(&b, "<b>%s</b>\n", html.EscapeString(res.Query))
	if fb := strings.TrimSpace(res.FallbackQuery); fb != "" {
		fmt.Fprintf(&b, "<i>Показаны результаты для похожего запроса: «%s»</i>\n", html.EscapeString(fb))
	}
	fmt.Fprintf(&b, "<i>%s</i>\n\n", cityLabel(cityFilter))

	if len(res.Offers) > 0 {
		b.WriteString("<b>В магазинах</b>\n")
		for i, o := range res.Offers {
			if i >= 4 {
				break
			}
			pricePart := ""
			if o.PriceBYN != "" {
				pricePart = fmt.Sprintf(" · <b>%s BYN</b>", html.EscapeString(o.PriceBYN))
			}
			title := html.EscapeString(truncateUTF16(cleanDisplayTitle(o.Title), 58))
			if o.URL != "" {
				fmt.Fprintf(&b, "• <a href=\"%s\">%s</a>%s — <i>%s%s</i>\n",
					html.EscapeString(o.URL), title, pricePart,
					html.EscapeString(SourceLabel(o.Source)), offerStockSummary(o, cityFilter),
				)
			} else {
				fmt.Fprintf(&b, "• %s%s — <i>%s%s</i>\n",
					title, pricePart,
					html.EscapeString(SourceLabel(o.Source)), offerStockSummary(o, cityFilter),
				)
			}
		}
	}

	if len(res.Digital) > 0 {
		if len(res.Offers) > 0 {
			b.WriteString("\n")
		}
		b.WriteString("<b>Открытые библиотеки</b>\n")
		for i, d := range res.Digital {
			if i >= 2 {
				break
			}
			writeDigitalLine(&b, d)
		}
	}

	if warn := formatFailedSourcesWarning(res.FailedSources); warn != "" {
		b.WriteString("\n")
		b.WriteString(warn)
	}
	return b.String()
}

func writeDigitalLine(b *strings.Builder, d domain.DigitalBook) {
	author := ""
	if d.Author != "" {
		author = " — " + html.EscapeString(truncate(d.Author, 40))
	}
	fmt.Fprintf(b, "— <b>%s</b>%s <i>(%s)</i>\n",
		html.EscapeString(truncate(d.Title, 65)),
		author,
		html.EscapeString(DigitalSourceLabel(d.Source)),
	)
	var links []string
	if d.PDFURL != "" {
		links = append(links, fmt.Sprintf(`<a href="%s">PDF</a>`, html.EscapeString(d.PDFURL)))
	}
	if d.EPUBURL != "" {
		links = append(links, fmt.Sprintf(`<a href="%s">EPUB</a>`, html.EscapeString(d.EPUBURL)))
	}
	if d.ReaderURL != "" {
		links = append(links, fmt.Sprintf(`<a href="%s">Читать онлайн</a>`, html.EscapeString(d.ReaderURL)))
	}
	if len(links) > 0 {
		fmt.Fprintf(b, "  %s\n", strings.Join(links, " · "))
	}
}

// FilterOfferStores returns unique in-stock addresses for one offer matching cityFilter.
func FilterOfferStores(offer domain.BookOffer, cityFilter string) (matched []domain.StoreStock, hasOtherCities bool) {
	seen := make(map[string]struct{})
	for _, st := range offer.Stores {
		if !st.InStock {
			continue
		}
		if cityFilter == domain.CityMinsk && !st.IsMinsk() {
			hasOtherCities = true
			continue
		}
		key := strings.ToLower(strings.TrimSpace(st.Address))
		if key == "" {
			continue
		}
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		matched = append(matched, st)
	}
	return matched, hasOtherCities
}

func offerStockSummary(o domain.BookOffer, cityFilter string) string {
	lang := langTextLabel(o.Language)
	prefix := ""
	if lang != "" {
		prefix = " · " + lang
	}
	inStock := 0
	for _, st := range o.Stores {
		if st.InStock {
			inStock++
		}
	}
	if cityFilter == domain.CityMinsk {
		if n := o.MinskStoresCount(); n > 0 {
			return fmt.Sprintf("%s · Минск (%d маг.)", prefix, n)
		}
		if inStock > 0 {
			return fmt.Sprintf("%s · нет в Минске (РБ: %d)", prefix, inStock)
		}
		return prefix
	}
	if inStock > 0 {
		return fmt.Sprintf("%s · в наличии (%d)", prefix, inStock)
	}
	return prefix
}

// ProviderLabel returns a human-readable Russian name for any store or digital provider ID.
func ProviderLabel(src string) string {
	switch src {
	case "belkniga", "bukvaeshka", "officeton", "chitatel":
		return SourceLabel(src)
	case "wikisource", "wikisource.ru", "wikisource.en":
		return "Викитека"
	case "archive.org":
		return "Internet Archive"
	case "openlibrary":
		return "Open Library"
	case "gutendex", "gutenberg":
		return "Project Gutenberg"
	default:
		return src
	}
}

func formatFailedSourcesWarning(failed []string) string {
	if len(failed) == 0 {
		return ""
	}
	seen := make(map[string]struct{}, len(failed))
	labels := make([]string, 0, len(failed))
	for _, src := range failed {
		lbl := strings.TrimSpace(ProviderLabel(src))
		if lbl == "" {
			continue
		}
		if _, dup := seen[lbl]; dup {
			continue
		}
		seen[lbl] = struct{}{}
		labels = append(labels, lbl)
	}
	if len(labels) == 0 {
		return ""
	}
	return fmt.Sprintf("<i>Не удалось получить данные: %s — результаты могут быть неполными.</i>",
		html.EscapeString(strings.Join(labels, ", ")))
}

// SourceLabel returns a readable Russian display name for a bookstore provider.
func SourceLabel(src string) string {
	switch src {
	case "belkniga":
		return "Белкнига"
	case "bukvaeshka":
		return "Букваешка"
	case "officeton":
		return "Офистон Маркет"
	case "chitatel":
		return "Читатель.by"
	default:
		return src
	}
}

// DigitalSourceLabel returns a clear Russian label explaining what each open library is.
func DigitalSourceLabel(src string) string {
	switch src {
	case "wikisource.ru":
		return "Викитека (классика)"
	case "wikisource.en":
		return "Викитека (EN)"
	case "archive.org":
		return "Internet Archive"
	case "openlibrary":
		return "Open Library"
	case "gutendex", "gutenberg":
		return "Project Gutenberg"
	default:
		return src
	}
}

func langTag(lang string) string {
	switch lang {
	case domain.LangEN:
		return "EN"
	case domain.LangBilingual:
		return "EN/RU"
	default:
		return ""
	}
}

func langTextLabel(lang string) string {
	switch lang {
	case domain.LangEN:
		return "Оригинал EN"
	case domain.LangBilingual:
		return "Билингва"
	case domain.LangRU:
		return "Русский"
	default:
		return ""
	}
}

func cityLabel(city string) string {
	if city == domain.CityBelarus {
		return "Вся Беларусь"
	}
	return "Минск"
}

func langFilterLabel(lang string) string {
	if lang == domain.LangEN {
		return "Только оригиналы (EN)"
	}
	return "Все языки"
}

func truncate(s string, maxRunes int) string {
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes-1]) + "…"
}

func utf16Len(s string) int {
	total := 0
	for _, r := range s {
		n := utf16.RuneLen(r)
		if n < 0 {
			n = 1
		}
		total += n
	}
	return total
}

func truncateUTF16(s string, maxUnits int) string {
	if maxUnits <= 0 {
		return ""
	}
	if utf16Len(s) <= maxUnits {
		return s
	}
	if maxUnits == 1 {
		return "…"
	}
	var b strings.Builder
	units := 0
	for _, r := range s {
		n := utf16.RuneLen(r)
		if n < 0 {
			n = 1
		}
		if units+n > maxUnits-1 {
			break
		}
		b.WriteRune(r)
		units += n
	}
	b.WriteRune('…')
	return b.String()
}

func visibleUTF16Len(htmlText string) int {
	var plain strings.Builder
	plain.Grow(len(htmlText))
	inTag := false
	for _, r := range htmlText {
		if r == '<' {
			inTag = true
			continue
		}
		if r == '>' {
			inTag = false
			continue
		}
		if !inTag {
			plain.WriteRune(r)
		}
	}
	return utf16Len(html.UnescapeString(plain.String()))
}
