package bot

import (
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

func TestFormatSearchList_TwoStepAndOriginalFilter(t *testing.T) {
	res := domain.SearchResult{
		Query: "The Great Gatsby",
		Offers: []domain.BookOffer{
			{
				Source:   "officeton",
				Title:    "The Great Gatsby",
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
	if !strings.Contains(allMsg, "Выбери издание для подробностей") {
		t.Fatalf("expected 2-step selection prompt, got:\n%s", allMsg)
	}
	if !strings.Contains(allMsg, "Офистон Маркет") || !strings.Contains(allMsg, "Internet Archive") {
		t.Fatalf("expected readable store and archive labels, got:\n%s", allMsg)
	}
	if strings.ContainsAny(allMsg, "📖🇬🇧🔤📱📍⭐🔍🌍") {
		t.Fatalf("expected clean emoji-free Telegram typography, got:\n%s", allMsg)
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
	digitals := []domain.DigitalBook{{
		Source:    "wikisource.ru",
		Title:     "Мастер и Маргарита",
		PDFURL:    "https://ru.wikisource.org/1.pdf",
		ReaderURL: "https://ru.wikisource.org/wiki/1",
	}}

	caption := FormatOfferCaption(offer)
	if len([]rune(caption)) > 1024 {
		t.Fatalf("caption exceeds Telegram 1024 rune limit: %d", len([]rune(caption)))
	}
	if !strings.Contains(caption, "17.47 BYN") || !strings.Contains(caption, "М. Булгаков") {
		t.Fatalf("unexpected caption: %s", caption)
	}

	minskDetail := FormatOfferDetail(offer, domain.CityMinsk, digitals, false)
	if strings.Count(minskDetail, "пр-т Победителей, 11") != 1 {
		t.Fatalf("expected deduplicated Minsk store, got:\n%s", minskDetail)
	}
	if strings.Contains(minskDetail, "Машерова") {
		t.Fatalf("expected Brest store hidden under Minsk filter, got:\n%s", minskDetail)
	}
	if !strings.Contains(minskDetail, "Викитека") {
		t.Fatalf("expected readable Wikisource label, got:\n%s", minskDetail)
	}

	byDetail := FormatOfferDetail(offer, domain.CityBelarus, nil, true)
	if !strings.Contains(byDetail, "Машерова") || !strings.Contains(byDetail, "Победителей") {
		t.Fatalf("expected both Minsk and Brest in All-Belarus mode, got:\n%s", byDetail)
	}
}

func TestFormatOfferDetail_NoMinskStoresShowsHint(t *testing.T) {
	offer := domain.BookOffer{
		Source: "belkniga", Title: "Редкая книга", PriceBYN: "10.00", URL: "https://belkniga.by/r/",
		Stores: []domain.StoreStock{{City: "Брест", Address: "г. Брест, ул. Советская, 1", InStock: true}},
	}
	msg := FormatOfferDetail(offer, domain.CityMinsk, nil, true)
	if !strings.Contains(msg, "В Минске сейчас нет в наличии") {
		t.Fatalf("expected regional fallback hint, got: %s", msg)
	}
}
