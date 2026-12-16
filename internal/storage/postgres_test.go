package storage

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/IvanNas-cmd/bookfinder-by/internal/domain"
)

func TestNormalizeKey(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"  Мастер   и   Маргарита ", "мастер и маргарита"},
		{"Фёдор  Достоевский", "федор достоевский"},
		{"Think\tPython\n2e", "think python 2e"},
		{"   ", ""},
	}
	for _, tc := range cases {
		if got := normalizeKey(tc.in); got != tc.want {
			t.Errorf("normalizeKey(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestPostgresStore_Integration(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("skipping PostgreSQL integration test: set TEST_DATABASE_URL to enable")
	}

	ctx := context.Background()
	st, err := NewPostgres(ctx, dsn)
	if err != nil {
		t.Fatalf("NewPostgres: %v", err)
	}
	defer st.Close()

	const testKey = "__test_integration_book__"
	const expiredKey = "__test_expired_book__"
	const uid int64 = 999001
	t.Cleanup(func() {
		_, _ = st.pool.Exec(ctx, `DELETE FROM search_cache WHERE query_key IN ($1, $2)`, cacheKey(testKey), cacheKey(expiredKey))
		_, _ = st.pool.Exec(ctx, `DELETE FROM user_prefs WHERE user_id = $1`, uid)
		_, _ = st.pool.Exec(ctx, `DELETE FROM favorites WHERE user_id = $1`, uid)
	})

	want := domain.SearchResult{
		Query: "Test Integration Book",
		Offers: []domain.BookOffer{
			{Source: "belkniga", Title: "Test Integration Book", PriceBYN: "25.50", URL: "https://belkniga.by/test"},
		},
	}

	if err := st.PutCachedSearch(ctx, "  "+testKey+" ", want, 10*time.Minute); err != nil {
		t.Fatalf("PutCachedSearch: %v", err)
	}

	got, ok, err := st.GetCachedSearch(ctx, testKey)
	if err != nil || !ok {
		t.Fatalf("GetCachedSearch hit expected, ok=%v err=%v", ok, err)
	}
	if !got.FromCache || len(got.Offers) != 1 || got.Offers[0].PriceBYN != "25.50" {
		t.Fatalf("unexpected cached result: %+v", got)
	}

	if err := st.PutCachedSearch(ctx, expiredKey, want, -1*time.Second); err != nil {
		t.Fatalf("PutCachedSearch expired: %v", err)
	}
	_, ok, err = st.GetCachedSearch(ctx, expiredKey)
	if err != nil || ok {
		t.Fatalf("expected cache miss for expired entry, ok=%v err=%v", ok, err)
	}
	if err := st.SetUserCity(ctx, uid, domain.CityBelarus); err != nil {
		t.Fatalf("SetUserCity: %v", err)
	}
	city, err := st.GetUserCity(ctx, uid)
	if err != nil || city != domain.CityBelarus {
		t.Fatalf("city = %q, err = %v", city, err)
	}
	if err := st.SetUserLang(ctx, uid, domain.LangEN); err != nil {
		t.Fatalf("SetUserLang: %v", err)
	}
	lang, err := st.GetUserLang(ctx, uid)
	if err != nil || lang != domain.LangEN {
		t.Fatalf("lang = %q, err = %v", lang, err)
	}

	if err := st.AddFavorite(ctx, uid, "Clean Code", "https://belkniga.by/test-clean-code"); err != nil {
		t.Fatalf("AddFavorite: %v", err)
	}
	if err := st.AddFavorite(ctx, uid, "Clean Code", "https://belkniga.by/test-clean-code"); err != nil {
		t.Fatalf("AddFavorite duplicate: %v", err)
	}
	favs, err := st.ListFavorites(ctx, uid, 10)
	if err != nil || len(favs) == 0 {
		t.Fatalf("ListFavorites failed: favs=%+v err=%v", favs, err)
	}
	deleted, err := st.DeleteFavorite(ctx, uid, favs[0].ID)
	if err != nil || !deleted {
		t.Fatalf("DeleteFavorite expected true, got deleted=%v err=%v", deleted, err)
	}
	deletedAgain, err := st.DeleteFavorite(ctx, uid, favs[0].ID)
	if err != nil || deletedAgain {
		t.Fatalf("DeleteFavorite second time expected false, got deleted=%v err=%v", deletedAgain, err)
	}
	favsAfter, err := st.ListFavorites(ctx, uid, 10)
	if err != nil {
		t.Fatalf("ListFavorites after delete failed: %v", err)
	}
	for _, f := range favsAfter {
		if f.ID == favs[0].ID {
			t.Fatalf("deleted favorite %d still present", favs[0].ID)
		}
	}
}
