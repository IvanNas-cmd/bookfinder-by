package bot

import (
	"fmt"
	"html"
	"net/url"
	"strings"
	"unicode"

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
	low := strings.ToLower(rawLang)
	return strings.Contains(low, "en") // matches "en", "eng", "english"
}

// FormatSearchList renders Step 1: a scannable numbered list of matching books before opening full details.
func FormatSearchList(res domain.SearchResult, cityFilter, langFilter string) string {
	var b strings.Builder

	fmt.Fprintf(&b, "<b>Результаты по запросу:</b> %s\n", html.EscapeString(res.Query))
	fmt.Fprintf(&b, "<i>%s · %s</i>", cityLabel(cityFilter), langFilterLabel(langFilter))
	if res.FromCache {
		b.WriteString(" · <i>из кэша</i>")
	}
	b.WriteString("\n\n")

	offers, digitals := FilterResultByLang(res, langFilter)
	if len(offers) == 0 && len(digitals) == 0 {
		if langFilter == domain.LangEN && (len(res.Offers) > 0 || len(res.Digital) > 0) {
			b.WriteString("Книг <b>строго в оригинале (EN)</b> по этому запросу не нашлось.\n")
			b.WriteString("Нажми кнопку <b>«Все языки»</b> ниже — в выдаче есть переводы или издания с параллельным текстом.")
		} else {
			b.WriteString("Ничего точного по этому названию не нашлось.\n")
			b.WriteString("Попробуй указать только ключевое слово названия или фамилию автора (например: <code>Идиот</code> или <code>Harry Potter</code>).")
		}
		return b.String()
	}

	b.WriteString("<b>Выбери нужное издание кнопкой ниже:</b>\n\n")

	num := 0
	for _, io := range offers {
		if num >= 6 {
			break
		}
		num++
		o := io.Offer
		icon := langBadgeIcon(o.Language)
		authorPart := ""
		if o.Author != "" {
			authorPart = " — " + html.EscapeString(truncate(o.Author, 28))
		}
		pricePart := ""
		if o.PriceBYN != "" {
			pricePart = fmt.Sprintf(" · <b>%s BYN</b>", html.EscapeString(o.PriceBYN))
		}
		stockPart := offerStockSummary(o, cityFilter)
		fmt.Fprintf(&b, "<b>%d.</b> %s <b>%s</b>%s%s\n   <i>%s%s</i>\n",
			num, icon, html.EscapeString(truncate(o.Title, 58)), authorPart, pricePart,
			html.EscapeString(SourceLabel(o.Source)), stockPart,
		)
	}

	if len(digitals) > 0 {
		b.WriteString("\n<b>Открытые библиотеки (бесплатно):</b>\n")
		shownDig := 0
		for _, id := range digitals {
			if shownDig >= 3 {
				break
			}
			shownDig++
			num++
			d := id.Book
			authorPart := ""
			if d.Author != "" {
				authorPart = " — " + html.EscapeString(truncate(d.Author, 26))
			}
			fmt.Fprintf(&b, "<b>%d.</b> 📱 <b>%s</b>%s\n   <i>%s</i>\n",
				num, html.EscapeString(truncate(d.Title, 56)), authorPart,
				html.EscapeString(DigitalSourceLabel(d.Source)),
			)
		}
	}

	if len(res.FailedSources) > 0 {
		fmt.Fprintf(&b, "\n<i>Не ответили вовремя: %s</i>", html.EscapeString(strings.Join(res.FailedSources, ", ")))
	}
	return b.String()
}

// FormatOfferCaption builds the caption for an offer's cover photo (fits Telegram's 1024 rune limit).
func FormatOfferCaption(o domain.BookOffer) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s <b>%s</b>", langBadgeIcon(o.Language), html.EscapeString(truncate(o.Title, 110)))
	if o.Author != "" {
		fmt.Fprintf(&b, "\n<i>Автор: %s</i>", html.EscapeString(truncate(o.Author, 60)))
	}
	meta := []string{SourceLabel(o.Source)}
	if lbl := langTextLabel(o.Language); lbl != "" {
		meta = append(meta, lbl)
	}
	if o.PriceBYN != "" {
		meta = append(meta, o.PriceBYN+" BYN")
	}
	fmt.Fprintf(&b, "\n<b>%s</b>", html.EscapeString(strings.Join(meta, " · ")))

	if o.Description != "" {
		fmt.Fprintf(&b, "\n\n<b>О книге:</b>\n%s", html.EscapeString(truncate(o.Description, 650)))
	}
	return b.String()
}

// FormatOfferDetail renders Step 2: stores, addresses, and matching free digital editions for ONE selected offer.
func FormatOfferDetail(o domain.BookOffer, cityFilter string, digitals []domain.DigitalBook, includeHeader bool) string {
	var b strings.Builder
	if includeHeader {
		fmt.Fprintf(&b, "%s <b>%s</b>\n", langBadgeIcon(o.Language), html.EscapeString(truncate(o.Title, 110)))
		if o.Author != "" {
			fmt.Fprintf(&b, "<i>Автор: %s</i>\n", html.EscapeString(truncate(o.Author, 60)))
		}
		meta := []string{SourceLabel(o.Source)}
		if lbl := langTextLabel(o.Language); lbl != "" {
			meta = append(meta, lbl)
		}
		if o.PriceBYN != "" {
			meta = append(meta, "<b>"+html.EscapeString(o.PriceBYN)+" BYN</b>")
		}
		b.WriteString(strings.Join(meta, " · "))
		b.WriteString("\n")
		if o.Description != "" {
			fmt.Fprintf(&b, "\n<b>О книге:</b>\n%s\n", html.EscapeString(truncate(o.Description, 500)))
		}
		b.WriteString("\n")
	}

	if o.URL != "" {
		fmt.Fprintf(&b, "🛒 <a href=\"%s\">Страница книги в «%s»</a>\n\n",
			html.EscapeString(o.URL), html.EscapeString(SourceLabel(o.Source)))
	}

	b.WriteString("<b>Где купить / забрать:</b>\n")
	matchedStores, hasOtherCities := FilterOfferStores(o, cityFilter)
	switch {
	case len(matchedStores) > 0:
		maxStores := 8
		for i, st := range matchedStores {
			if i >= maxStores {
				fmt.Fprintf(&b, "<i>...и ещё %d маг.</i>\n", len(matchedStores)-maxStores)
				break
			}
			mapURL := "https://yandex.by/maps/?text=" + url.QueryEscape(st.Address)
			avail := ""
			if st.Availability != "" {
				avail = " (" + html.EscapeString(st.Availability) + ")"
			}
			fmt.Fprintf(&b, "• <a href=\"%s\">%s</a>%s\n",
				html.EscapeString(mapURL),
				html.EscapeString(truncate(st.Address, 85)),
				avail,
			)
		}
	case cityFilter == domain.CityMinsk && hasOtherCities:
		b.WriteString("<i>В Минске сейчас нет в наличии, но книга есть в других городах РБ (нажми «Вся Беларусь»).</i>\n")
	default:
		b.WriteString("<i>Точные остатки по точкам не указаны — проверь наличие по ссылке на сайт магазина.</i>\n")
	}

	if len(digitals) > 0 {
		b.WriteString("\n<b>Открытые архивы (бесплатно и легально):</b>\n")
		for i, d := range digitals {
			if i >= 2 {
				break
			}
			writeDigitalLine(&b, d)
		}
	}

	return b.String()
}

// FormatDigitalDetail renders Step 2 when a user clicks a free digital edition.
func FormatDigitalDetail(d domain.DigitalBook) string {
	var b strings.Builder
	fmt.Fprintf(&b, "📱 <b>%s</b>\n", html.EscapeString(truncate(d.Title, 110)))
	if d.Author != "" {
		fmt.Fprintf(&b, "<i>Автор: %s</i>\n", html.EscapeString(truncate(d.Author, 70)))
	}
	fmt.Fprintf(&b, "Источник: <b>%s</b>\n\n", html.EscapeString(DigitalSourceLabel(d.Source)))

	var links []string
	if d.ReaderURL != "" {
		links = append(links, fmt.Sprintf("📖 <a href=\"%s\">Читать онлайн</a>", html.EscapeString(d.ReaderURL)))
	}
	if d.PDFURL != "" {
		links = append(links, fmt.Sprintf("📄 <a href=\"%s\">Скачать PDF</a>", html.EscapeString(d.PDFURL)))
	}
	if d.EPUBURL != "" {
		links = append(links, fmt.Sprintf("📲 <a href=\"%s\">Скачать EPUB</a>", html.EscapeString(d.EPUBURL)))
	}
	if len(links) > 0 {
		b.WriteString(strings.Join(links, "\n"))
		b.WriteString("\n\n")
	}
	b.WriteString("<i>Открытый легальный источник: здесь доступны книги в общественном достоянии и свободные издания.</i>")
	return b.String()
}

// FormatSearchResult keeps backward compatibility for Telegram Inline Mode and unit checks.
func FormatSearchResult(res domain.SearchResult, cityFilter string) string {
	return FormatSearchList(res, cityFilter, domain.LangAll)
}

func writeDigitalLine(b *strings.Builder, d domain.DigitalBook) {
	author := ""
	if d.Author != "" {
		author = " — " + html.EscapeString(truncate(d.Author, 40))
	}
	fmt.Fprintf(b, "• <b>%s</b>%s <i>(%s)</i>\n",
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
		fmt.Fprintf(b, "   %s\n", strings.Join(links, " · "))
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
	if cityFilter == domain.CityMinsk {
		if n := o.MinskStoresCount(); n > 0 {
			return fmt.Sprintf("%s · Минск (%d маг.)", prefix, n)
		}
	}
	inStock := 0
	for _, st := range o.Stores {
		if st.InStock {
			inStock++
		}
	}
	if inStock > 0 {
		return fmt.Sprintf("%s · в наличии (%d)", prefix, inStock)
	}
	return prefix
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
	case "archive.org":
		return "Internet Archive (открытый архив)"
	case "openlibrary":
		return "Open Library"
	case "gutendex":
		return "Project Gutenberg (EPUB)"
	default:
		return src
	}
}

func langBadgeIcon(lang string) string {
	switch lang {
	case domain.LangEN:
		return "🇬🇧"
	case domain.LangBilingual:
		return "🔤"
	default:
		return "📖"
	}
}

func langTextLabel(lang string) string {
	switch lang {
	case domain.LangEN:
		return "Оригинал (EN)"
	case domain.LangBilingual:
		return "Билингва / с коммент."
	case domain.LangRU:
		return "На русском"
	default:
		return ""
	}
}

func cityLabel(city string) string {
	if city == domain.CityBelarus {
		return "📍 Вся Беларусь"
	}
	return "📍 Минск"
}

func langFilterLabel(lang string) string {
	if lang == domain.LangEN {
		return "🇬🇧 Только оригиналы (EN)"
	}
	return "🌍 Все языки"
}

func truncate(s string, maxRunes int) string {
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes-1]) + "…"
}
