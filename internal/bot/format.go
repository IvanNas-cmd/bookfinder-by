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

// FormatBookPreview returns the best available cover URL and a short HTML caption (<= 950 runes)
// containing the book title and publisher synopsis for Telegram SendPhoto.
func FormatBookPreview(res domain.SearchResult) (coverURL string, caption string) {
	var title, desc, price string

	for _, o := range res.Offers {
		if title == "" && o.Title != "" {
			title = o.Title
			price = o.PriceBYN
		}
		if coverURL == "" && o.CoverURL != "" {
			coverURL = o.CoverURL
		}
		if desc == "" && o.Description != "" {
			desc = o.Description
		}
	}
	for _, d := range res.Digital {
		if title == "" && d.Title != "" {
			title = d.Title
		}
		if coverURL == "" && d.CoverURL != "" {
			coverURL = d.CoverURL
		}
	}

	if coverURL == "" && desc == "" {
		return "", ""
	}
	if title == "" {
		title = res.Query
	}

	var b strings.Builder
	fmt.Fprintf(&b, "<b>%s</b>", html.EscapeString(truncate(title, 100)))
	if price != "" {
		fmt.Fprintf(&b, " — от <b>%s BYN</b>", html.EscapeString(price))
	}
	if desc != "" {
		fmt.Fprintf(&b, "\n\n<b>О книге:</b>\n%s", html.EscapeString(truncate(desc, 750)))
	}
	return coverURL, b.String()
}

// FormatSearchResult renders a Telegram HTML message with deduplicated bookstore addresses
// and legal digital links (PDF / EPUB / online reader).
func FormatSearchResult(res domain.SearchResult, cityFilter string) string {
	var b strings.Builder

	scopeLabel := "Минск"
	if cityFilter == domain.CityBelarus {
		scopeLabel = "Вся Беларусь"
	}

	fmt.Fprintf(&b, "<b>Результаты по запросу:</b> %s\n", html.EscapeString(res.Query))
	fmt.Fprintf(&b, "<i>Регион: %s</i>", scopeLabel)
	if res.FromCache {
		b.WriteString(" · <i>из кэша</i>")
	}
	b.WriteString("\n\n")

	// Section 1: Belarusian Bookstores (editions + deduplicated physical addresses)
	b.WriteString("<b>1. В книжных магазинах</b>\n")
	if len(res.Offers) == 0 {
		b.WriteString("В Белкниге и Букваешке совпадений не найдено.\n\n")
	} else {
		shownOffers := 0
		for _, offer := range res.Offers {
			if shownOffers >= 3 {
				break
			}
			shownOffers++
			src := sourceLabel(offer.Source)
			price := ""
			if offer.PriceBYN != "" {
				price = fmt.Sprintf(" — <b>%s BYN</b>", html.EscapeString(offer.PriceBYN))
			}
			if offer.URL != "" {
				fmt.Fprintf(&b, "• <a href=\"%s\">%s</a> (%s)%s\n",
					html.EscapeString(offer.URL),
					html.EscapeString(truncate(offer.Title, 75)),
					src,
					price,
				)
			} else {
				fmt.Fprintf(&b, "• %s (%s)%s\n",
					html.EscapeString(truncate(offer.Title, 75)),
					src,
					price,
				)
			}
		}

		// Deduplicated store list across matched offers so identical Minsk addresses are never repeated.
		uniqueStores, hasOtherCities := collectUniqueStores(res.Offers, cityFilter)
		switch {
		case len(uniqueStores) > 0:
			b.WriteString("\n<b>Адреса в наличии:</b>\n")
			maxStores := 6
			for i, st := range uniqueStores {
				if i >= maxStores {
					fmt.Fprintf(&b, "<i>...и ещё %d маг.</i>\n", len(uniqueStores)-maxStores)
					break
				}
				mapURL := "https://yandex.by/maps/?text=" + url.QueryEscape(st.Address)
				avail := ""
				if st.Availability != "" {
					avail = " (" + html.EscapeString(st.Availability) + ")"
				}
				fmt.Fprintf(&b, "— <a href=\"%s\">%s</a>%s\n",
					html.EscapeString(mapURL),
					html.EscapeString(truncate(st.Address, 80)),
					avail,
				)
			}
		case cityFilter == domain.CityMinsk && hasOtherCities:
			b.WriteString("<i>В Минске сейчас нет в наличии, но книга есть в других городах РБ (нажми «Показать всю Беларусь»).</i>\n")
		default:
			b.WriteString("<i>Наличие по адресам уточняйте на странице товара.</i>\n")
		}
		b.WriteString("\n")
	}

	// Section 2: Legal Digital / PDF / EPUB
	b.WriteString("<b>2. Читать / Скачать (легально, открытые библиотеки)</b>\n")
	if len(res.Digital) == 0 {
		b.WriteString("Бесплатной открытой версии (PDF/EPUB) не найдено — книга, вероятно, под авторским правом.\n")
	} else {
		for i, d := range res.Digital {
			if i >= 4 {
				break
			}
			author := ""
			if d.Author != "" {
				author = " — " + html.EscapeString(truncate(d.Author, 45))
			}
			fmt.Fprintf(&b, "• <b>%s</b>%s <i>(%s)</i>\n",
				html.EscapeString(truncate(d.Title, 70)),
				author,
				html.EscapeString(d.Source),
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
				fmt.Fprintf(&b, "   %s\n", strings.Join(links, " · "))
			}
		}
	}

	if len(res.FailedSources) > 0 {
		fmt.Fprintf(&b, "\n<i>Не ответили вовремя: %s</i>", html.EscapeString(strings.Join(res.FailedSources, ", ")))
	}

	return b.String()
}

func collectUniqueStores(offers []domain.BookOffer, cityFilter string) (matched []domain.StoreStock, hasOtherCities bool) {
	seen := make(map[string]struct{})
	for _, offer := range offers {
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
	}
	return matched, hasOtherCities
}

func sourceLabel(src string) string {
	switch src {
	case "belkniga":
		return "Белкнига"
	case "bukvaeshka":
		return "Букваешка"
	default:
		return src
	}
}

func truncate(s string, maxRunes int) string {
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes-1]) + "…"
}
