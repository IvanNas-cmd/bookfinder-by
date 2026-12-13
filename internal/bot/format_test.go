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

func TestFormatSearchResult_DeduplicatesStoresAndFormats(t *testing.T) {
	sharedStore := domain.StoreStock{
		StoreName: "Светоч", City: "Минск", Address: "г. Минск, пр-т Победителей, 11", Availability: "Достаточно", InStock: true,
	}
	brestStore := domain.StoreStock{
		StoreName: "Асвета", City: "Брест", Address: "г. Брест, пр. Машерова, 57", Availability: "Мало", InStock: true,
	}
	res := domain.SearchResult{
		Query: "Мастер & Маргарита",
		Offers: []domain.BookOffer{
			{Source: "belkniga", Title: "Мастер & Маргарита (изд. 1)", PriceBYN: "17.47", URL: "https://belkniga.by/1/", Stores: []domain.StoreStock{sharedStore, brestStore}},
			{Source: "belkniga", Title: "Мастер & Маргарита (изд. 2)", PriceBYN: "23.93", URL: "https://belkniga.by/2/", Stores: []domain.StoreStock{sharedStore}},
		},
		Digital: []domain.DigitalBook{{
			Source:    "archive.org",
			Title:     "Master and Margarita",
			Author:    "M. Bulgakov",
			PDFURL:    "https://archive.org/download/m/m.pdf",
			EPUBURL:   "https://archive.org/download/m/m.epub",
			ReaderURL: "https://archive.org/details/m",
		}},
	}

	minskMsg := FormatSearchResult(res, domain.CityMinsk)
	if !strings.Contains(minskMsg, "Мастер &amp; Маргарита") {
		t.Fatalf("expected HTML escaping, got: %s", minskMsg)
	}
	if strings.Count(minskMsg, "пр-т Победителей, 11") != 1 {
		t.Fatalf("expected Minsk address deduplicated to 1 occurrence, got %d in:\n%s", strings.Count(minskMsg, "пр-т Победителей, 11"), minskMsg)
	}
	if strings.Contains(minskMsg, "Машерова") {
		t.Fatalf("Minsk filter should hide Brest store: %s", minskMsg)
	}
	if !strings.Contains(minskMsg, ">PDF<") || !strings.Contains(minskMsg, ">EPUB<") || !strings.Contains(minskMsg, ">Читать онлайн<") {
		t.Fatalf("expected PDF, EPUB, and online reader links: %s", minskMsg)
	}

	byMsg := FormatSearchResult(res, domain.CityBelarus)
	if !strings.Contains(byMsg, "Победителей") || !strings.Contains(byMsg, "Машерова") {
		t.Fatalf("Belarus filter should include both Minsk and Brest stores: %s", byMsg)
	}
}

func TestFormatSearchResult_NoMinskStoresShowsHint(t *testing.T) {
	res := domain.SearchResult{
		Query: "Редкая книга",
		Offers: []domain.BookOffer{{
			Source: "belkniga", Title: "Редкая книга", PriceBYN: "10.00", URL: "https://belkniga.by/r/",
			Stores: []domain.StoreStock{{City: "Брест", Address: "г. Брест, ул. Советская, 1", InStock: true}},
		}},
	}
	msg := FormatSearchResult(res, domain.CityMinsk)
	if !strings.Contains(msg, "В Минске сейчас нет в наличии") {
		t.Fatalf("expected regional fallback hint, got: %s", msg)
	}
}

func TestFormatBookPreview_LongCaptionFitsTelegramLimit(t *testing.T) {
	res := domain.SearchResult{
		Query: "Преступление и наказание",
		Offers: []domain.BookOffer{{
			Title:       "Преступление и наказание",
			PriceBYN:    "16.02",
			CoverURL:    "https://belkniga.by/upload/iblock/07b/cover.jpg",
			Description: strings.Repeat("Очень длинная аннотация книги. ", 80),
		}},
	}
	cover, caption := FormatBookPreview(res)
	if cover != "https://belkniga.by/upload/iblock/07b/cover.jpg" {
		t.Fatalf("unexpected cover: %q", cover)
	}
	if len([]rune(caption)) > 1024 {
		t.Fatalf("caption exceeds Telegram 1024 rune limit: %d", len([]rune(caption)))
	}
	if !strings.Contains(caption, "О книге:") || !strings.Contains(caption, "16.02 BYN") {
		t.Fatalf("unexpected caption: %s", caption)
	}
}
