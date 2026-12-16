package bot

import (
	"fmt"
	"strings"
	"testing"

	"github.com/IvanNas-cmd/bookfinder-by/internal/domain"
)

func TestValidateQuery(t *testing.T) {
	cases := []struct {
		name    string
		in      string
		wantOK  bool
		wantOut string
	}{
		{"valid russian", "  Преступление\tи\nнаказание ", true, "Преступление и наказание"},
		{"valid english", "Go 1.26", true, "Go 1.26"},
		{"too short", "а", false, ""},
		{"empty", "   ", false, ""},
		{"emoji only", "📚🔥👍", false, ""},
		{"too long", strings.Repeat("книга ", 30), false, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, msg := ValidateQuery(tc.in)
			if tc.wantOK && (msg != "" || got != tc.wantOut) {
				t.Fatalf("ValidateQuery(%q) = (%q, %q), want (%q, \"\")", tc.in, got, msg, tc.wantOut)
			}
			if !tc.wantOK && msg == "" {
				t.Fatalf("ValidateQuery(%q) expected validation error", tc.in)
			}
		})
	}
}

func TestCleanDisplayTitle(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{`Книга "1984" Джордж Оруэлл`, `"1984" Джордж Оруэлл`},
		{`Книга «Преступление и наказание»`, `Преступление и наказание`},
		{`Книга на английском языке "Harry Potter 1-3 Box Set: A Magical", Rowling J.K.`, `"Harry Potter 1-3 Box Set: A Magical", Rowling J.K.`},
		{`Книга: «Мастер и Маргарита» — купить в Минске`, `Мастер и Маргарита`},
		{`Электронная книга Идиот | chitatel.by`, `Идиот`},
		{`Книга джунглей`, `Книга джунглей`},
		{`Книга перемен`, `Книга перемен`},
		{`Книга о вкусной и здоровой пище`, `Книга о вкусной и здоровой пище`},
	}
	for _, tc := range cases {
		if got := cleanDisplayTitle(tc.in); got != tc.want {
			t.Fatalf("cleanDisplayTitle(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestFormatSearchList_TwoStepAndOriginalFilter(t *testing.T) {
	res := domain.SearchResult{
		Query:         "The Great Gatsby",
		FallbackQuery: "Great Gatsby",
		Offers: []domain.BookOffer{
			{
				Source:   "officeton",
				Title:    "Книга «The Great Gatsby»",
				Author:   "F. Scott Fitzgerald",
				Language: domain.LangEN,
				PriceBYN: "39.90",
				URL:      "https://officetonmarket.by/1",
				Stores: []domain.StoreStock{
					{City: "Минск", Address: "пр-т Победителей, 9", InStock: true},
				},
			},
			{
				Source:   "belkniga",
				Title:    "The Great Gatsby = Великий Гэтсби",
				Language: domain.LangBilingual,
				PriceBYN: "15.00",
				URL:      "https://belkniga.by/2",
			},
		},
		Digital: []domain.DigitalBook{{
			Source:    "archive.org",
			Title:     "The Great Gatsby",
			Author:    "F. Scott Fitzgerald",
			Language:  "eng",
			PDFURL:    "https://archive.org/1.pdf",
			ReaderURL: "https://archive.org/details/1",
		}},
	}

	allMsg := FormatSearchList(res, domain.CityMinsk, domain.LangAll)
	if !strings.Contains(allMsg, "Выбери номер ниже") {
		t.Fatalf("expected compact selection prompt, got:\n%s", allMsg)
	}
	if !strings.Contains(allMsg, "Показаны результаты для похожего запроса: «Great Gatsby»") {
		t.Fatalf("expected fallback query notice, got:\n%s", allMsg)
	}
	if !strings.Contains(allMsg, "<b>В магазинах (2)</b>") || !strings.Contains(allMsg, "Бесплатно: 1") {
		t.Fatalf("expected stores tab header with digital count, got:\n%s", allMsg)
	}
	if !strings.Contains(allMsg, "Офистон Маркет") || strings.Contains(allMsg, "Книга «The Great Gatsby»") {
		t.Fatalf("expected readable store label and cleaned title, got:\n%s", allMsg)
	}
	if strings.ContainsAny(allMsg, "📖🇬🇧🔤📱📍⭐🔍🌍") {
		t.Fatalf("expected clean emoji-free Telegram typography, got:\n%s", allMsg)
	}

	digMsg := FormatSearchListTab(res, domain.CityMinsk, domain.LangAll, TabDigital)
	if !strings.Contains(digMsg, "<b>Бесплатно (1)</b>") || !strings.Contains(digMsg, "Internet Archive · PDF, Онлайн") {
		t.Fatalf("expected digital tab list with format badges, got:\n%s", digMsg)
	}

	enOffers, enDigital := FilterResultByLang(res, domain.LangEN)
	if len(enOffers) != 1 || enOffers[0].Index != 0 {
		t.Fatalf("expected only original EN offer with preserved index 0, got %+v", enOffers)
	}
	if len(enDigital) != 1 {
		t.Fatalf("expected EN digital edition retained, got %d", len(enDigital))
	}
}

func TestFormatOfferDetail_IsolatedStoresPerEdition(t *testing.T) {
	sharedStore := domain.StoreStock{
		StoreName: "Светоч", City: "Минск", Address: "г. Минск, пр-т Победителей, 11", Availability: "Достаточно", InStock: true,
	}
	brestStore := domain.StoreStock{
		StoreName: "Асвета", City: "Брест", Address: "г. Брест, пр. Машерова, 57", Availability: "Мало", InStock: true,
	}
	offer := domain.BookOffer{
		Source:      "belkniga",
		Title:       "Мастер & Маргарита",
		Author:      "М. Булгаков",
		Language:    domain.LangRU,
		PriceBYN:    "17.47",
		URL:         "https://belkniga.by/1/",
		CoverURL:    "https://belkniga.by/upload/iblock/07b/cover.jpg",
		Description: strings.Repeat("Очень длинная аннотация книги. ", 60),
		Stores:      []domain.StoreStock{sharedStore, sharedStore, brestStore},
	}

	caption := FormatOfferCaption(offer)
	if len([]rune(caption)) > 1024 {
		t.Fatalf("caption exceeds Telegram 1024 rune limit: %d", len([]rune(caption)))
	}
	if len([]rune(caption)) > 450 {
		t.Fatalf("expected concise caption (~280 char description), got %d runes:\n%s", len([]rune(caption)), caption)
	}
	if !strings.Contains(caption, "17.47 BYN") || !strings.Contains(caption, "М. Булгаков") {
		t.Fatalf("unexpected caption: %s", caption)
	}

	minskDetail := FormatOfferDetail(offer, domain.CityMinsk, false)
	if strings.Count(minskDetail, "пр-т Победителей, 11") != 1 {
		t.Fatalf("expected deduplicated Minsk store, got:\n%s", minskDetail)
	}
	if !strings.Contains(minskDetail, "Наличие в Минске (1)") {
		t.Fatalf("expected Minsk store counter header, got:\n%s", minskDetail)
	}
	if strings.Contains(minskDetail, "Машерова") {
		t.Fatalf("expected Brest store hidden under Minsk filter, got:\n%s", minskDetail)
	}
	if strings.Contains(minskDetail, "Открытые архивы") || strings.Contains(minskDetail, "Открыть страницу") {
		t.Fatalf("did not expect duplicate archive block or raw store anchor in detail text, got:\n%s", minskDetail)
	}

	byDetail := FormatOfferDetail(offer, domain.CityBelarus, true)
	if !strings.Contains(byDetail, "Наличие по Беларуси (2)") || !strings.Contains(byDetail, "Машерова") || !strings.Contains(byDetail, "Победителей") {
		t.Fatalf("expected both Minsk and Brest in All-Belarus mode, got:\n%s", byDetail)
	}
}

func TestFormatOfferDetail_NoMinskStoresShowsHint(t *testing.T) {
	offer := domain.BookOffer{
		Source: "belkniga", Title: "Редкая книга", PriceBYN: "10.00", URL: "https://belkniga.by/r/",
		Stores: []domain.StoreStock{{City: "Брест", Address: "г. Брест, ул. Советская, 1", InStock: true}},
	}
	msg := FormatOfferDetail(offer, domain.CityMinsk, true)
	if !strings.Contains(msg, "В Минске сейчас нет в наличии") {
		t.Fatalf("expected regional fallback hint, got: %s", msg)
	}
}

func TestFormatDigitalDetail_ConciseLayout(t *testing.T) {
	d := domain.DigitalBook{
		Source:    "openlibrary",
		Title:     `Книга "Pride and Prejudice"`,
		Author:    "Jane Austen",
		Language:  "eng",
		PDFURL:    "https://archive.org/download/p/p.pdf",
		EPUBURL:   "https://archive.org/download/p/p.epub",
		ReaderURL: "https://archive.org/details/p",
	}
	msg := FormatDigitalDetail(d, "belkniga")
	if !strings.Contains(msg, "<code>EN</code>") || !strings.Contains(msg, "Jane Austen") || !strings.Contains(msg, "Open Library") {
		t.Fatalf("expected concise digital header, got:\n%s", msg)
	}
	if strings.Contains(msg, `<a href=`) {
		t.Fatalf("digital links should use native URL buttons rather than duplicate body anchors, got:\n%s", msg)
	}
	if !strings.Contains(msg, "Белкнига") {
		t.Fatalf("expected partial failure warning preserved, got:\n%s", msg)
	}
}

func TestIsEnglishDigital(t *testing.T) {
	trueCases := []string{"en", "eng", "english", "en, ru", "en-US", "ENG"}
	for _, lang := range trueCases {
		if !isEnglishDigital(lang) {
			t.Fatalf("expected isEnglishDigital(%q) = true", lang)
		}
	}
	falseCases := []string{"french", "armenian", "slovene", "ru", "rus", ""}
	for _, lang := range falseCases {
		if isEnglishDigital(lang) {
			t.Fatalf("expected isEnglishDigital(%q) = false", lang)
		}
	}
}

func TestFormatOfferCaption_LimitsWithEntitiesAndEmoji(t *testing.T) {
	offer := domain.BookOffer{
		Source:      "officeton",
		Language:    domain.LangEN,
		PriceBYN:    "49.90",
		Title:       strings.Repeat(`"A&B<C>📘"`, 20),
		Author:      strings.Repeat(`"Auth&Or<1>✍️"`, 10),
		Description: strings.Repeat(`Long "quoted" & <tagged> text 📙 `, 60),
	}

	caption := FormatOfferCaption(offer)
	if vLen := visibleUTF16Len(caption); vLen > 1024 {
		t.Fatalf("caption visible UTF-16 length exceeds 1024: %d", vLen)
	}
	if rLen := len([]rune(caption)); rLen > 1024 {
		t.Fatalf("caption raw rune length exceeds 1024: %d", rLen)
	}
	if strings.Count(caption, "<b>") != strings.Count(caption, "</b>") {
		t.Fatalf("unbalanced <b> tags in caption: %s", caption)
	}
	if strings.Count(caption, "<code>") != strings.Count(caption, "</code>") {
		t.Fatalf("unbalanced <code> tags in caption: %s", caption)
	}
}

func TestFormatOfferDetail_EscapingMapsAvailabilityAndPartialFailure(t *testing.T) {
	offer := domain.BookOffer{
		Source:      `custom<shop>&"1"`,
		Title:       "1984",
		Author:      "George Orwell",
		Language:    domain.LangEN,
		PriceBYN:    "31.20",
		URL:         "https://example.com/1984",
		Description: strings.Repeat("Очень длинная аннотация для проверки лимита 4096 символов. ", 90),
		Stores: []domain.StoreStock{{
			City:         "Минск",
			Address:      "ул. Немига, 5",
			Availability: strings.Repeat("В наличии в магазине ", 6),
			InStock:      true,
		}},
	}

	out := FormatOfferDetail(offer, domain.CityMinsk, true, "chitatel", "belkniga", "wikisource", "openlibrary")
	if vLen := visibleUTF16Len(out); vLen > 4096 {
		t.Fatalf("detail visible UTF-16 length exceeds 4096: %d", vLen)
	}
	if strings.Contains(out, `<shop>`) {
		t.Fatalf("expected unescaped source tag escaped, got:\n%s", out)
	}
	if !strings.Contains(out, "custom&lt;shop&gt;&amp;&#34;1&#34;") {
		t.Fatalf("expected escaped source label, got:\n%s", out)
	}
	// Yandex Maps link should include city when street address lacks city name.
	if !strings.Contains(out, "yandex.by/maps/?text=%D0%9C%D0%B8%D0%BD%D1%81%D0%BA") {
		t.Fatalf("expected city prepended in Yandex Maps link, got:\n%s", out)
	}
	// Availability should be truncated cleanly.
	if !strings.Contains(out, "…)") {
		t.Fatalf("expected truncated availability with ellipsis, got:\n%s", out)
	}
	for _, lbl := range []string{"Читатель.by", "Белкнига", "Викитека", "Open Library"} {
		if !strings.Contains(out, lbl) {
			t.Fatalf("expected Russian provider label %q in partial failure warning, got:\n%s", lbl, out)
		}
	}
}

func TestFormatSearchList_EmptyPartialFailureAndMinskSummary(t *testing.T) {
	// 1. Empty results with failed sources still shows Russian warning.
	emptyRes := domain.SearchResult{
		Query:         "Редкая книга",
		FailedSources: []string{"chitatel", "belkniga"},
	}
	emptyMsg := FormatSearchList(emptyRes, domain.CityMinsk, domain.LangAll)
	if !strings.Contains(emptyMsg, "Читатель.by") || !strings.Contains(emptyMsg, "Белкнига") || !strings.Contains(emptyMsg, "неполными") {
		t.Fatalf("expected partial failure warning on empty result, got:\n%s", emptyMsg)
	}

	// 2. EN filter empty with non-EN hits shows exact other-language count.
	ruOnlyRes := domain.SearchResult{
		Query: "Мастер и Маргарита",
		Offers: []domain.BookOffer{
			{Source: "belkniga", Title: "Мастер и Маргарита", Language: domain.LangRU, Stores: []domain.StoreStock{{City: "Брест", InStock: true}}},
		},
		Digital: []domain.DigitalBook{
			{Source: "wikisource.ru", Title: "Мастер и Маргарита", Language: "ru"},
		},
	}
	enEmpty := FormatSearchList(ruOnlyRes, domain.CityMinsk, domain.LangEN)
	if !strings.Contains(enEmpty, "На других языках найдено: <b>2</b>") {
		t.Fatalf("expected count of other-language editions, got:\n%s", enEmpty)
	}

	// 3. Minsk mode with 0 Minsk stores but regional stock says "нет в Минске (РБ: N)" and shows "Показаны 6 из N".
	var manyOffers []domain.BookOffer
	for i := 0; i < 8; i++ {
		manyOffers = append(manyOffers, domain.BookOffer{
			Source:   "belkniga",
			Title:    fmt.Sprintf("Издание %d", i+1),
			Language: domain.LangRU,
			Stores: []domain.StoreStock{
				{City: "Брест", Address: "г. Брест", InStock: true},
				{City: "Гродно", Address: "г. Гродно", InStock: true},
			},
		})
	}
	manyMsg := FormatSearchList(domain.SearchResult{Query: "Книга", Offers: manyOffers}, domain.CityMinsk, domain.LangAll)
	if !strings.Contains(manyMsg, "нет в Минске (РБ: 2)") {
		t.Fatalf("expected Minsk-aware regional stock summary, got:\n%s", manyMsg)
	}
	if !strings.Contains(manyMsg, "Показаны 6 из 8 изданий") {
		t.Fatalf("expected shown 6 of 8 counter, got:\n%s", manyMsg)
	}
}

func TestFormatFavoritesList_EnforcesTelegram4096Limit(t *testing.T) {
	favs := make([]domain.FavoriteBook, 20)
	longURL := "https://belkniga.by/catalog/very/long/path/" + strings.Repeat("segment/", 28)
	for i := range favs {
		favs[i] = domain.FavoriteBook{
			ID:    int64(i + 1),
			Title: fmt.Sprintf("Книга %02d %s", i+1, strings.Repeat("Название ", 12)),
			URL:   fmt.Sprintf("%s%d", longURL, i+1),
		}
	}

	text, shown := FormatFavoritesList(favs)
	if vLen := visibleUTF16Len(text); vLen > 4096 {
		t.Fatalf("favorites visible UTF-16 length exceeds 4096: %d", vLen)
	}
	if rLen := len([]rune(text)); rLen > 4096 {
		t.Fatalf("favorites raw rune length exceeds 4096: %d", rLen)
	}
	if len(shown) == 0 || len(shown) >= len(favs) {
		t.Fatalf("expected partial truncated favorites slice, got len(shown)=%d of %d", len(shown), len(favs))
	}
	if !strings.Contains(text, fmt.Sprintf("Показаны первые %d из %d", len(shown), len(favs))) {
		t.Fatalf("expected footer count in favorites output, got:\n%s", text)
	}
}

func TestSortOffers_PriceAscendingAndMissingLast(t *testing.T) {
	input := []IndexedOffer{
		{Index: 0, Offer: domain.BookOffer{Source: "belkniga", Title: "Book 35", PriceBYN: "35.00"}},
		{Index: 1, Offer: domain.BookOffer{Source: "chitatel", Title: "No Price"}},
		{Index: 2, Offer: domain.BookOffer{Source: "officeton", Title: "Book 12.50 A", PriceBYN: "12,50"}},
		{Index: 3, Offer: domain.BookOffer{Source: "belkniga", Title: "Zero Price", PriceBYN: "0"}},
		{Index: 4, Offer: domain.BookOffer{Source: "bukvaeshka", Title: "Book 12.50 B", PriceBYN: "12.50"}},
		{Index: 5, Offer: domain.BookOffer{Source: "chitatel", Title: "Book 19.90", PriceBYN: "19.90"}},
		{Index: 6, Offer: domain.BookOffer{Source: "belkniga", Title: "Neg Price", PriceBYN: "-5"}},
	}

	rel := SortOffers(input, SortRelevance)
	if len(rel) != len(input) || rel[0].Index != 0 || rel[1].Index != 1 {
		t.Fatalf("expected SortRelevance to preserve original order, got %+v", rel)
	}

	sorted := SortOffers(input, SortPrice)
	wantOrder := []int{2, 4, 5, 0, 1, 3, 6}
	if len(sorted) != len(wantOrder) {
		t.Fatalf("unexpected sorted length %d", len(sorted))
	}
	for i, wantIdx := range wantOrder {
		if sorted[i].Index != wantIdx {
			t.Fatalf("sorted[%d].Index = %d, want %d (full=%+v)", i, sorted[i].Index, wantIdx, sorted)
		}
	}

	res := domain.SearchResult{
		Query: "Книга",
		Offers: []domain.BookOffer{
			input[0].Offer,
			input[2].Offer,
		},
	}
	view := FormatSearchListView(res, domain.CityMinsk, domain.LangAll, TabOffers, SortPrice)
	if !strings.Contains(view, "сначала дешёвые") {
		t.Fatalf("expected price sort badge in header, got:\n%s", view)
	}
	idxFirst := strings.Index(view, "Book 12.50 A")
	idxSecond := strings.Index(view, "Book 35")
	if idxFirst < 0 || idxSecond < 0 || idxFirst > idxSecond {
		t.Fatalf("expected cheapest offer rendered first, got:\n%s", view)
	}
}

func TestSanitizeEPUBFilename(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "strips store boilerplate",
			in:   `Книга «Преступление и наказание»`,
			want: "Преступление и наказание.epub",
		},
		{
			name: "replaces forbidden chars and control runes",
			in:   "War: \"Peace\" / <Part\\1>*?|\nTest",
			want: "War Peace Part 1 Test.epub",
		},
		{
			name: "avoids double epub extension",
			in:   "1984.EPUB",
			want: "1984.epub",
		},
		{
			name: "empty or punctuation falls back to book.epub",
			in:   `/:*?"<>|...`,
			want: "book.epub",
		},
		{
			name: "clamps overly long title",
			in:   strings.Repeat("А", 80),
			want: strings.Repeat("А", 60) + ".epub",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := sanitizeEPUBFilename(tc.in); got != tc.want {
				t.Fatalf("sanitizeEPUBFilename(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}
