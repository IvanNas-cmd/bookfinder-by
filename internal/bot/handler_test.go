package bot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	tgbot "github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/IvanNas-cmd/bookfinder-by/internal/domain"
)

type captureDeadlineFinder struct {
	hasDeadline bool
	remaining   time.Duration
	gotQuery    string
}

func (f *captureDeadlineFinder) Search(ctx context.Context, query string) (domain.SearchResult, error) {
	f.gotQuery = query
	if dl, ok := ctx.Deadline(); ok {
		f.hasDeadline = true
		f.remaining = time.Until(dl)
	}
	return domain.SearchResult{}, errors.New("abort before telegram api call")
}

func TestHandleInlineQuery_SetsEightSecondTimeout(t *testing.T) {
	finder := &captureDeadlineFinder{}
	h := NewHandler(finder, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))

	h.handleInlineQuery(context.Background(), nil, &models.InlineQuery{
		ID:    "iq-1",
		Query: "1984",
	})

	if finder.gotQuery != "1984" {
		t.Fatalf("expected query %q, got %q", "1984", finder.gotQuery)
	}
	if !finder.hasDeadline {
		t.Fatalf("expected inline search context to have a deadline")
	}
	if finder.remaining <= 0 || finder.remaining > inlineQueryTimeout {
		t.Fatalf("expected remaining timeout within (0, %v], got %v", inlineQueryTimeout, finder.remaining)
	}
}

type stubUserStore struct {
	mu      sync.Mutex
	cities  map[int64]string
	langs   map[int64]string
	favs    map[int64][]domain.FavoriteBook
	nextID  int64
	addErr  error
	listErr error
	delErr  error
}

func newStubUserStore() *stubUserStore {
	return &stubUserStore{
		cities: make(map[int64]string),
		langs:  make(map[int64]string),
		favs:   make(map[int64][]domain.FavoriteBook),
		nextID: 1,
	}
}

func (s *stubUserStore) GetUserCity(_ context.Context, userID int64) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c, ok := s.cities[userID]; ok {
		return c, nil
	}
	return domain.CityMinsk, nil
}

func (s *stubUserStore) SetUserCity(_ context.Context, userID int64, city string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cities[userID] = city
	return nil
}

func (s *stubUserStore) GetUserLang(_ context.Context, userID int64) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if l, ok := s.langs[userID]; ok {
		return l, nil
	}
	return domain.LangAll, nil
}

func (s *stubUserStore) SetUserLang(_ context.Context, userID int64, lang string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.langs[userID] = lang
	return nil
}

func (s *stubUserStore) AddFavorite(_ context.Context, userID int64, title, rawURL string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.addErr != nil {
		return s.addErr
	}
	for _, f := range s.favs[userID] {
		if f.URL == rawURL {
			return nil
		}
	}
	s.favs[userID] = append([]domain.FavoriteBook{{ID: s.nextID, Title: title, URL: rawURL}}, s.favs[userID]...)
	s.nextID++
	return nil
}

func (s *stubUserStore) ListFavorites(_ context.Context, userID int64, limit int) ([]domain.FavoriteBook, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.listErr != nil {
		return nil, s.listErr
	}
	items := s.favs[userID]
	if limit > 0 && len(items) > limit {
		items = items[:limit]
	}
	out := make([]domain.FavoriteBook, len(items))
	copy(out, items)
	return out, nil
}

func (s *stubUserStore) DeleteFavorite(_ context.Context, userID, favID int64) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.delErr != nil {
		return false, s.delErr
	}
	items := s.favs[userID]
	for i, f := range items {
		if f.ID == favID {
			s.favs[userID] = append(items[:i], items[i+1:]...)
			return true, nil
		}
	}
	return false, nil
}

type stubFinderFunc func(ctx context.Context, query string) (domain.SearchResult, error)

func (f stubFinderFunc) Search(ctx context.Context, query string) (domain.SearchResult, error) {
	return f(ctx, query)
}

type tgAPICall struct {
	Method           string
	ChatID           string
	MessageID        string
	Text             string
	Caption          string
	ReplyMarkup      string
	CallbackQueryID  string
	AnswerText       string
	ShowAlert        string
	Action           string
	DocumentFilename string
	DocumentSize     int64
}

type fakeTGServer struct {
	srv      *httptest.Server
	bot      *tgbot.Bot
	mu       sync.Mutex
	calls    []tgAPICall
	nextMsg  atomic.Int64
	failSend atomic.Bool
}

func newFakeTGServer(t *testing.T) *fakeTGServer {
	t.Helper()
	f := &fakeTGServer{}
	f.nextMsg.Store(100)

	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		method := parts[len(parts)-1]

		_ = r.ParseMultipartForm(4 << 20)
		_ = r.ParseForm()
		call := tgAPICall{
			Method:          method,
			ChatID:          r.FormValue("chat_id"),
			MessageID:       r.FormValue("message_id"),
			Text:            r.FormValue("text"),
			Caption:         r.FormValue("caption"),
			ReplyMarkup:     r.FormValue("reply_markup"),
			CallbackQueryID: r.FormValue("callback_query_id"),
			AnswerText:      r.FormValue("text"),
			ShowAlert:       r.FormValue("show_alert"),
			Action:          r.FormValue("action"),
		}
		if r.MultipartForm != nil {
			if files := r.MultipartForm.File["document"]; len(files) > 0 {
				call.DocumentFilename = files[0].Filename
				call.DocumentSize = files[0].Size
			}
		}
		f.mu.Lock()
		f.calls = append(f.calls, call)
		f.mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		if method == "sendPhoto" && f.failSend.Load() {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"ok":false,"error_code":400,"description":"Bad Request: wrong file identifier"}`))
			return
		}

		switch method {
		case "deleteMessage", "answerCallbackQuery", "sendChatAction":
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
		default:
			id := f.nextMsg.Add(1)
			resp := map[string]any{
				"ok": true,
				"result": map[string]any{
					"message_id": id,
					"chat":       map[string]any{"id": 100, "type": "private"},
					"date":       1,
					"text":       "ok",
				},
			}
			_ = json.NewEncoder(w).Encode(resp)
		}
	}))
	t.Cleanup(f.srv.Close)

	b, err := tgbot.New("12345:test-token", tgbot.WithServerURL(f.srv.URL), tgbot.WithSkipGetMe())
	if err != nil {
		t.Fatalf("tgbot.New: %v", err)
	}
	f.bot = b
	return f
}

func (f *fakeTGServer) allCalls() []tgAPICall {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]tgAPICall, len(f.calls))
	copy(out, f.calls)
	return out
}

func (f *fakeTGServer) callsFor(method string) []tgAPICall {
	var out []tgAPICall
	for _, c := range f.allCalls() {
		if c.Method == method {
			out = append(out, c)
		}
	}
	return out
}

func assertKeyboardCallbacksValid(t *testing.T, name string, kb *models.InlineKeyboardMarkup) {
	t.Helper()
	if kb == nil {
		return
	}
	for rIdx, row := range kb.InlineKeyboard {
		for cIdx, btn := range row {
			if btn.URL != "" && btn.CallbackData != "" {
				t.Fatalf("%s[%d][%d] sets both URL and CallbackData", name, rIdx, cIdx)
			}
			if btn.CallbackData == "" {
				continue
			}
			if len(btn.CallbackData) > maxCallbackDataBytes {
				t.Fatalf("%s[%d][%d] CallbackData exceeds 64 bytes (%d): %q",
					name, rIdx, cIdx, len(btn.CallbackData), btn.CallbackData)
			}
		}
	}
}

func TestCallbackDataWithin64Bytes(t *testing.T) {
	const sid = "deadbeef"
	res := domain.SearchResult{
		Query:         strings.Repeat("Достоевский", 10),
		FailedSources: []string{"belkniga"},
		Offers: []domain.BookOffer{
			{Source: "belkniga", Title: "Идиот", Language: domain.LangRU, PriceBYN: "20.00", URL: "https://belkniga.by/1"},
			{Source: "officeton", Title: "Идиот (2)", Language: domain.LangRU, PriceBYN: "15.00", URL: "https://officetonmarket.by/2"},
		},
		Digital: []domain.DigitalBook{
			{Source: "wikisource.ru", Title: "Идиот", Language: "ru", EPUBURL: "https://ws-export.wmcloud.org/tool/book.php", ReaderURL: "https://ru.wikisource.org/wiki/1"},
		},
	}

	assertKeyboardCallbacksValid(t, "searchListOffersRel", searchListKeyboard(sid, res, domain.CityMinsk, domain.LangAll, TabOffers, SortRelevance))
	assertKeyboardCallbacksValid(t, "searchListOffersPrice", searchListKeyboard(sid, res, domain.CityMinsk, domain.LangAll, TabOffers, SortPrice))
	assertKeyboardCallbacksValid(t, "searchListDigitalTab", searchListKeyboard(sid, res, domain.CityMinsk, domain.LangAll, TabDigital, SortRelevance))
	assertKeyboardCallbacksValid(t, "searchListENEmpty", searchListKeyboard(sid, domain.SearchResult{
		Query: "Идиот", Offers: res.Offers, FailedSources: []string{"chitatel"},
	}, domain.CityMinsk, domain.LangEN, TabOffers, SortRelevance))
	assertKeyboardCallbacksValid(t, "searchListAllEmptyFallback", searchListKeyboard(sid, domain.SearchResult{
		Query: "Несуществующая книга", FailedSources: []string{"chitatel"},
	}, domain.CityMinsk, domain.LangAll, TabOffers, SortRelevance))
	assertKeyboardCallbacksValid(t, "offerDetailWorstCase", offerDetailKeyboard(sid, res.Offers[0], 999999, domain.CityMinsk, true, true, math.MaxInt64))
	assertKeyboardCallbacksValid(t, "digitalDetail", digitalDetailKeyboard(sid, res.Digital[0], 999999))
	assertKeyboardCallbacksValid(t, "startKeyboard", startKeyboard(domain.CityMinsk, domain.LangAll))
	assertKeyboardCallbacksValid(t, "cityKeyboard", cityKeyboard(domain.CityBelarus))
	assertKeyboardCallbacksValid(t, "langKeyboard", langKeyboard(domain.LangEN))
	assertKeyboardCallbacksValid(t, "favoritesWorstCase", favoritesKeyboard([]domain.FavoriteBook{
		{ID: math.MaxInt64, Title: "Test", URL: "https://example.com"},
	}))
	// 120 Cyrillic runes (240 bytes) must be clamped strictly <= 64 bytes.
	longCyrillic := strings.Repeat("Преступление", 10)
	assertKeyboardCallbacksValid(t, "expiredCyrillic", expiredKeyboard(longCyrillic))
}

func TestSessions_IsolationExpiryAndOldestEviction(t *testing.T) {
	h := NewHandler(nil, newStubUserStore(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	h.maxSess = 2
	h.sessTTL = 50 * time.Millisecond

	sidA := h.saveSession(10, domain.SearchResult{Query: "Книга A", Offers: []domain.BookOffer{{Title: "A"}}})
	time.Sleep(5 * time.Millisecond)
	sidB := h.saveSession(10, domain.SearchResult{Query: "Книга B", Offers: []domain.BookOffer{{Title: "B"}}})

	// Both sessions exist concurrently and stay isolated.
	if resA, ok := h.getSession(10, sidA); !ok || resA.Query != "Книга A" {
		t.Fatalf("expected session A, got ok=%v res=%+v", ok, resA)
	}
	if resB, ok := h.getSession(10, sidB); !ok || resB.Query != "Книга B" {
		t.Fatalf("expected session B, got ok=%v res=%+v", ok, resB)
	}
	// Cross-user access must fail.
	if _, ok := h.getSession(999, sidA); ok {
		t.Fatalf("expected cross-user access denied")
	}

	// Saving 3rd session evicts oldest (sidA) while preserving sidB.
	sidC := h.saveSession(20, domain.SearchResult{Query: "Книга C"})
	if _, ok := h.getSession(10, sidA); ok {
		t.Fatalf("expected oldest session A evicted")
	}
	if _, ok := h.getSession(10, sidB); !ok {
		t.Fatalf("expected newer session B preserved after eviction")
	}
	if _, ok := h.getSession(20, sidC); !ok {
		t.Fatalf("expected newest session C present")
	}

	// After TTL, sessions expire.
	time.Sleep(65 * time.Millisecond)
	if _, ok := h.getSession(10, sidB); ok {
		t.Fatalf("expected session B expired after TTL")
	}
}

func TestExecuteSearch_WaitingStatusAndFastPathPartialFailure(t *testing.T) {
	t.Run("sends typing and edits waiting message into list", func(t *testing.T) {
		tg := newFakeTGServer(t)
		store := newStubUserStore()
		finder := stubFinderFunc(func(context.Context, string) (domain.SearchResult, error) {
			time.Sleep(25 * time.Millisecond)
			return domain.SearchResult{
				Query: "Идиот",
				Offers: []domain.BookOffer{
					{Source: "belkniga", Title: "Идиот 1", URL: "https://b/1"},
					{Source: "bukvaeshka", Title: "Идиот 2", URL: "https://b/2"},
				},
			}, nil
		})
		h := NewHandler(finder, store, slog.New(slog.NewTextHandler(io.Discard, nil)))
		h.typingInterval = 15 * time.Millisecond

		h.executeSearch(context.Background(), tg.bot, 1, 100, "Идиот")

		if len(tg.callsFor("sendChatAction")) == 0 {
			t.Fatalf("expected sendChatAction typing indicator")
		}
		sentMsgs := tg.callsFor("sendMessage")
		if len(sentMsgs) != 1 || !strings.Contains(sentMsgs[0].Text, "Ищу") {
			t.Fatalf("expected 1 waiting status message, got %+v", sentMsgs)
		}
		edits := tg.callsFor("editMessageText")
		if len(edits) != 1 || !strings.Contains(edits[0].Text, "Выбери номер ниже") {
			t.Fatalf("expected waiting message edited into list, got %+v", edits)
		}
	})

	t.Run("fast path includes partial failure warning, native URL button, and omits back button", func(t *testing.T) {
		tg := newFakeTGServer(t)
		store := newStubUserStore()
		finder := stubFinderFunc(func(context.Context, string) (domain.SearchResult, error) {
			return domain.SearchResult{
				Query:         "Редкая книга",
				FailedSources: []string{"chitatel"},
				Offers: []domain.BookOffer{{
					Source:   "belkniga",
					Title:    "Редкая книга",
					PriceBYN: "24.50",
					URL:      "https://belkniga.by/1",
					CoverURL: "https://belkniga.by/cover.jpg",
				}},
			}, nil
		})
		h := NewHandler(finder, store, slog.New(slog.NewTextHandler(io.Discard, nil)))
		h.executeSearch(context.Background(), tg.bot, 1, 100, "Редкая книга")

		if len(tg.callsFor("sendPhoto")) != 1 {
			t.Fatalf("expected cover photo sent")
		}
		if len(tg.callsFor("deleteMessage")) != 1 {
			t.Fatalf("expected waiting status message deleted after sending cover card")
		}
		sentMsgs := tg.callsFor("sendMessage")
		lastMsg := sentMsgs[len(sentMsgs)-1]
		if !strings.Contains(lastMsg.Text, "Читатель.by") || !strings.Contains(lastMsg.Text, "неполными") {
			t.Fatalf("expected partial failure warning in fast-path card, got:\n%s", lastMsg.Text)
		}
		if !strings.Contains(lastMsg.ReplyMarkup, "Открыть в Белкнига") || !strings.Contains(lastMsg.ReplyMarkup, `"https://belkniga.by/1"`) {
			t.Fatalf("expected native store URL button in fast-path card, got markup=%s", lastMsg.ReplyMarkup)
		}
		if strings.Contains(lastMsg.ReplyMarkup, "К списку") {
			t.Fatalf("did not expect Back button on fast-path single result, got markup=%s", lastMsg.ReplyMarkup)
		}
	})
}

func TestNavigation_CoverCleanupAndCityHeaderPreservation(t *testing.T) {
	tg := newFakeTGServer(t)
	store := newStubUserStore()
	h := NewHandler(nil, store, slog.New(slog.NewTextHandler(io.Discard, nil)))

	res := domain.SearchResult{
		Query:         "1984",
		FailedSources: []string{"officeton"},
		Offers: []domain.BookOffer{
			{
				Source:   "belkniga",
				Title:    "1984",
				URL:      "https://belkniga.by/1984",
				CoverURL: "https://belkniga.by/cover.jpg",
				Stores:   []domain.StoreStock{{City: "Брест", Address: "г. Брест, ул. Советская, 1", InStock: true}},
			},
			{Source: "bukvaeshka", Title: "1984 (2)", URL: "https://bukvaeshka.by/1984"},
		},
	}
	sid := h.saveSession(1, res)

	// 1. Pick offer with cover photo -> sends photo (msgID=101) + detail msg (msgID=102) and deletes list msg (50).
	h.handlePickCallback(context.Background(), tg.bot, &models.Update{
		CallbackQuery: &models.CallbackQuery{
			ID:   "cb-1",
			From: models.User{ID: 1},
			Data: fmt.Sprintf("pick:o:%s:0", sid),
			Message: models.MaybeInaccessibleMessage{
				Message: &models.Message{ID: 50, Chat: models.Chat{ID: 100}},
			},
		},
	})
	dels := tg.callsFor("deleteMessage")
	if len(dels) != 1 || dels[0].MessageID != "50" {
		t.Fatalf("expected list message 50 deleted when cover card opened, got %+v", dels)
	}
	sent := tg.callsFor("sendMessage")
	if len(sent) != 1 || !strings.Contains(sent[0].ReplyMarkup, `"list:b:`+sid+`:101:o"`) {
		t.Fatalf("expected back button carrying photoMsgID 101 and tab o, got %+v", sent)
	}
	if !strings.Contains(sent[0].ReplyMarkup, "Открыть в Белкнига") {
		t.Fatalf("expected native URL button on paper card, got markup=%s", sent[0].ReplyMarkup)
	}

	// 2. Click Back to list -> deletes photoMsgID 101 and edits detail msg 102 back into list.
	h.handleListCallback(context.Background(), tg.bot, &models.Update{
		CallbackQuery: &models.CallbackQuery{
			ID:   "cb-2",
			From: models.User{ID: 1},
			Data: fmt.Sprintf("list:b:%s:101:o", sid),
			Message: models.MaybeInaccessibleMessage{
				Message: &models.Message{ID: 102, Chat: models.Chat{ID: 100}},
			},
		},
	})
	dels = tg.callsFor("deleteMessage")
	if len(dels) != 2 || dels[1].MessageID != "101" {
		t.Fatalf("expected cover photo 101 deleted on back-to-list, got %+v", dels)
	}
	edits := tg.callsFor("editMessageText")
	if len(edits) != 1 || !strings.Contains(edits[0].Text, "Выбери номер ниже") {
		t.Fatalf("expected detail message edited back into search list, got %+v", edits)
	}

	// 3. Simulate photo fallback (hdr=1): switching city keeps header intact and preserves FailedSources.
	h.handlePickCallback(context.Background(), tg.bot, &models.Update{
		CallbackQuery: &models.CallbackQuery{
			ID:   "cb-3",
			From: models.User{ID: 1},
			Data: fmt.Sprintf("pick:c:%s:b:0:1:1:0", sid),
			Message: models.MaybeInaccessibleMessage{
				Message: &models.Message{ID: 103, Chat: models.Chat{ID: 100}},
			},
		},
	})
	edits = tg.callsFor("editMessageText")
	lastEdit := edits[len(edits)-1]
	if !strings.Contains(lastEdit.Text, "<b>1984</b>") || !strings.Contains(lastEdit.Text, "г. Брест, ул. Советская, 1") {
		t.Fatalf("expected header and Brest store preserved on city switch, got:\n%s", lastEdit.Text)
	}
	if !strings.Contains(lastEdit.Text, "Офистон Маркет") {
		t.Fatalf("expected FailedSources warning preserved on city switch, got:\n%s", lastEdit.Text)
	}
}

func TestExpiredAndInaccessibleCallbacks(t *testing.T) {
	tg := newFakeTGServer(t)
	h := NewHandler(nil, newStubUserStore(), slog.New(slog.NewTextHandler(io.Discard, nil)))

	// 1. Expired sid on search list replaces markup with retryq: button (<= 64 bytes).
	h.handlePickCallback(context.Background(), tg.bot, &models.Update{
		CallbackQuery: &models.CallbackQuery{
			ID:   "cb-exp",
			From: models.User{ID: 1},
			Data: "pick:o:deadbeef:0",
			Message: models.MaybeInaccessibleMessage{
				Message: &models.Message{
					ID:   77,
					Chat: models.Chat{ID: 100},
					Text: "Мастер и Маргарита\nМинск · Все языки",
				},
			},
		},
	})
	answers := tg.callsFor("answerCallbackQuery")
	if len(answers) != 1 || answers[0].ShowAlert != "true" {
		t.Fatalf("expected alert answer on expired callback, got %+v", answers)
	}
	mkEdits := tg.callsFor("editMessageReplyMarkup")
	if len(mkEdits) != 1 || !strings.Contains(mkEdits[0].ReplyMarkup, `"retryq:Мастер и Маргарита"`) {
		t.Fatalf("expected retryq keyboard on expired list, got %+v", mkEdits)
	}

	// 2. Inaccessible message (>48h old, Message == nil) still answers callback cleanly.
	h.handlePickCallback(context.Background(), tg.bot, &models.Update{
		CallbackQuery: &models.CallbackQuery{
			ID:   "cb-old",
			From: models.User{ID: 1},
			Data: "pick:o:deadbeef:0",
			Message: models.MaybeInaccessibleMessage{
				InaccessibleMessage: &models.InaccessibleMessage{Chat: models.Chat{ID: 100}, MessageID: 1},
			},
		},
	})
	answers = tg.callsFor("answerCallbackQuery")
	if len(answers) != 2 || answers[1].CallbackQueryID != "cb-old" {
		t.Fatalf("expected answerCallbackQuery for inaccessible message, got %+v", answers)
	}
}

func TestFavorites_AddErrorEPUBFallbackAndDelete(t *testing.T) {
	tg := newFakeTGServer(t)
	store := newStubUserStore()
	h := NewHandler(nil, store, slog.New(slog.NewTextHandler(io.Discard, nil)))

	sid := h.saveSession(1, domain.SearchResult{
		Query: "Crime and Punishment",
		Digital: []domain.DigitalBook{{
			Source:  "gutendex",
			Title:   "Crime and Punishment",
			EPUBURL: "https://gutenberg.org/2554.epub",
		}},
	})

	// 1. AddFavorite DB error must alert user instead of falsely claiming success.
	store.addErr = errors.New("db down")
	h.handleFavoriteCallback(context.Background(), tg.bot, &models.Update{
		CallbackQuery: &models.CallbackQuery{
			ID:   "cb-fav-err",
			From: models.User{ID: 1},
			Data: fmt.Sprintf("fav:d:%s:0", sid),
		},
	})
	answers := tg.callsFor("answerCallbackQuery")
	if len(answers) != 1 || !strings.Contains(answers[0].AnswerText, "Не удалось сохранить") || answers[0].ShowAlert != "true" {
		t.Fatalf("expected error alert when AddFavorite fails, got %+v", answers)
	}

	// 2. Digital EPUB-only fallback saves cleanly.
	store.addErr = nil
	h.handleFavoriteCallback(context.Background(), tg.bot, &models.Update{
		CallbackQuery: &models.CallbackQuery{
			ID:   "cb-fav-ok",
			From: models.User{ID: 1},
			Data: fmt.Sprintf("fav:d:%s:0", sid),
		},
	})
	favs, _ := store.ListFavorites(context.Background(), 1, 10)
	if len(favs) != 1 || favs[0].URL != "https://gutenberg.org/2554.epub" {
		t.Fatalf("expected EPUB favorite saved, got %+v", favs)
	}

	// 3. /favorites renders delete button.
	h.handleFavorites(context.Background(), tg.bot, &models.Update{
		Message: &models.Message{
			ID:   20,
			Chat: models.Chat{ID: 100},
			From: &models.User{ID: 1},
			Text: "/favorites",
		},
	})
	sent := tg.callsFor("sendMessage")
	delCB := fmt.Sprintf("fav:del:%d", favs[0].ID)
	if len(sent) != 1 || !strings.Contains(sent[0].ReplyMarkup, delCB) {
		t.Fatalf("expected delete callback %q in /favorites message, got %+v", delCB, sent)
	}

	// 4. Deleting favorite removes from store and updates /favorites message in place.
	h.handleFavoriteCallback(context.Background(), tg.bot, &models.Update{
		CallbackQuery: &models.CallbackQuery{
			ID:   "cb-del",
			From: models.User{ID: 1},
			Data: delCB,
			Message: models.MaybeInaccessibleMessage{
				Message: &models.Message{ID: 101, Chat: models.Chat{ID: 100}},
			},
		},
	})
	favsAfter, _ := store.ListFavorites(context.Background(), 1, 10)
	if len(favsAfter) != 0 {
		t.Fatalf("expected favorite deleted from store, got %+v", favsAfter)
	}
	edits := tg.callsFor("editMessageText")
	if len(edits) != 1 || !strings.Contains(edits[0].Text, "В избранном пока пусто") {
		t.Fatalf("expected /favorites message edited to empty state, got %+v", edits)
	}
}

func TestSettingsCallback_DoesNotClobberStartWithOldSearch(t *testing.T) {
	tg := newFakeTGServer(t)
	store := newStubUserStore()
	h := NewHandler(nil, store, slog.New(slog.NewTextHandler(io.Discard, nil)))

	// User already has an active search session.
	_ = h.saveSession(1, domain.SearchResult{
		Query:  "Старый поиск",
		Offers: []domain.BookOffer{{Source: "belkniga", Title: "Старый поиск"}},
	})

	h.handleSettingsCallback(context.Background(), tg.bot, &models.Update{
		CallbackQuery: &models.CallbackQuery{
			ID:   "cb-set",
			From: models.User{ID: 1},
			Data: "set:c:s:b",
			Message: models.MaybeInaccessibleMessage{
				Message: &models.Message{ID: 88, Chat: models.Chat{ID: 100}},
			},
		},
	})

	edits := tg.callsFor("editMessageText")
	if len(edits) != 1 {
		t.Fatalf("expected 1 edit on /start message, got %d", len(edits))
	}
	if !strings.Contains(edits[0].Text, "BookFinder BY") || strings.Contains(edits[0].Text, "Старый поиск") {
		t.Fatalf("expected /start welcome text updated without clobbering by old search, got:\n%s", edits[0].Text)
	}
	city, _ := store.GetUserCity(context.Background(), 1)
	if city != domain.CityBelarus {
		t.Fatalf("expected user city updated to %q, got %q", domain.CityBelarus, city)
	}
}

func TestTabSwitchingAndDigitalURLButtons(t *testing.T) {
	tg := newFakeTGServer(t)
	h := NewHandler(nil, newStubUserStore(), slog.New(slog.NewTextHandler(io.Discard, nil)))

	res := domain.SearchResult{
		Query: "Pride and Prejudice",
		Offers: []domain.BookOffer{
			{Source: "officeton", Title: "Pride and Prejudice", PriceBYN: "29.00", URL: "https://officetonmarket.by/p"},
			{Source: "belkniga", Title: "Гордость и предубеждение", PriceBYN: "19.00", URL: "https://belkniga.by/p"},
		},
		Digital: []domain.DigitalBook{{
			Source:    "openlibrary",
			Title:     "Pride and Prejudice",
			Author:    "Jane Austen",
			Language:  "eng",
			PDFURL:    "https://archive.org/download/p/p.pdf",
			EPUBURL:   "https://archive.org/download/p/p.epub",
			ReaderURL: "https://archive.org/details/p",
		}},
	}
	sid := h.saveSession(1, res)

	// 1. Default search list keyboard sits on Offers tab and offers compact [1], [2] + tab switchers.
	offersKB := searchListKeyboard(sid, res, domain.CityMinsk, domain.LangAll, TabOffers, SortRelevance)
	assertKeyboardCallbacksValid(t, "offersKB", offersKB)
	if len(offersKB.InlineKeyboard[0]) != 2 || offersKB.InlineKeyboard[0][0].Text != "1" || offersKB.InlineKeyboard[0][1].CallbackData != "pick:o:"+sid+":1" {
		t.Fatalf("expected compact [1] [2] offer buttons, got %+v", offersKB.InlineKeyboard[0])
	}
	if offersKB.InlineKeyboard[1][1].CallbackData != "list:t:"+sid+":d" {
		t.Fatalf("expected digital tab switch button, got %+v", offersKB.InlineKeyboard[1])
	}

	// 2. Click Бесплатно tab -> edits message to digital tab with pick:d: buttons.
	h.handleListCallback(context.Background(), tg.bot, &models.Update{
		CallbackQuery: &models.CallbackQuery{
			ID:   "cb-tab",
			From: models.User{ID: 1},
			Data: "list:t:" + sid + ":d",
			Message: models.MaybeInaccessibleMessage{
				Message: &models.Message{ID: 55, Chat: models.Chat{ID: 100}},
			},
		},
	})
	edits := tg.callsFor("editMessageText")
	if len(edits) != 1 || !strings.Contains(edits[0].Text, "<b>Бесплатно (1)</b>") {
		t.Fatalf("expected digital tab text, got %+v", edits)
	}
	if !strings.Contains(edits[0].ReplyMarkup, `"pick:d:`+sid+`:0"`) || !strings.Contains(edits[0].ReplyMarkup, `"✓ Бесплатно (1)"`) {
		t.Fatalf("expected active digital tab keyboard, got markup=%s", edits[0].ReplyMarkup)
	}

	// 3. Pick digital card -> shows EPUB download button, direct URL buttons, and Back to digital tab.
	h.handlePickCallback(context.Background(), tg.bot, &models.Update{
		CallbackQuery: &models.CallbackQuery{
			ID:   "cb-dig",
			From: models.User{ID: 1},
			Data: "pick:d:" + sid + ":0",
			Message: models.MaybeInaccessibleMessage{
				Message: &models.Message{ID: 55, Chat: models.Chat{ID: 100}},
			},
		},
	})
	edits = tg.callsFor("editMessageText")
	cardEdit := edits[len(edits)-1]
	for _, want := range []string{"Получить EPUB в чат", `"dl:e:` + sid + `:0"`, "Открыть ссылку ↗", "Скачать PDF ↗", "Читать онлайн ↗", `"list:b:` + sid + `:0:d"`} {
		if !strings.Contains(cardEdit.ReplyMarkup, want) {
			t.Fatalf("expected %q in digital detail markup, got %s", want, cardEdit.ReplyMarkup)
		}
	}

	// 4. Back from digital detail returns directly to digital tab.
	h.handleListCallback(context.Background(), tg.bot, &models.Update{
		CallbackQuery: &models.CallbackQuery{
			ID:   "cb-back-dig",
			From: models.User{ID: 1},
			Data: "list:b:" + sid + ":0:d",
			Message: models.MaybeInaccessibleMessage{
				Message: &models.Message{ID: 55, Chat: models.Chat{ID: 100}},
			},
		},
	})
	edits = tg.callsFor("editMessageText")
	backEdit := edits[len(edits)-1]
	if !strings.Contains(backEdit.Text, "<b>Бесплатно (1)</b>") {
		t.Fatalf("expected back from digital card to preserve digital tab, got:\n%s", backEdit.Text)
	}

	// 5. Unsafe non-HTTP URL must not produce a Telegram URL button.
	unsafeKB := offerDetailKeyboard(sid, domain.BookOffer{Source: "belkniga", URL: "javascript:alert(1)"}, 0, domain.CityMinsk, true, false, 0)
	for _, row := range unsafeKB.InlineKeyboard {
		for _, btn := range row {
			if btn.URL != "" {
				t.Fatalf("did not expect unsafe URL button, got %+v", btn)
			}
		}
	}
}

func TestHandleDownloadEPUB(t *testing.T) {
	t.Run("success sends sanitized document with upload action", func(t *testing.T) {
		payload := append([]byte{0x50, 0x4B, 0x03, 0x04}, []byte("mimetypeapplication/epub+zip")...)
		src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/epub+zip")
			_, _ = w.Write(payload)
		}))
		defer src.Close()

		tg := newFakeTGServer(t)
		h := NewHandler(nil, newStubUserStore(), slog.New(slog.NewTextHandler(io.Discard, nil)))
		h.httpClient = src.Client()

		sid := h.saveSession(1, domain.SearchResult{
			Query: "1984",
			Digital: []domain.DigitalBook{{
				Source:  "gutenberg",
				Title:   `Книга «1984: /Classic*»`,
				Author:  "George Orwell",
				EPUBURL: src.URL + "/book.epub",
			}},
		})

		h.handleDownloadCallback(context.Background(), tg.bot, &models.Update{
			CallbackQuery: &models.CallbackQuery{
				ID:   "cb-dl-ok",
				From: models.User{ID: 1},
				Data: "dl:e:" + sid + ":0",
				Message: models.MaybeInaccessibleMessage{
					Message: &models.Message{ID: 10, Chat: models.Chat{ID: 100}},
				},
			},
		})

		answers := tg.callsFor("answerCallbackQuery")
		if len(answers) != 1 || answers[0].AnswerText != "Загружаю EPUB…" {
			t.Fatalf("expected immediate loading callback answer, got %+v", answers)
		}
		actions := tg.callsFor("sendChatAction")
		if len(actions) != 1 || actions[0].Action != string(models.ChatActionUploadDocument) {
			t.Fatalf("expected upload_document chat action, got %+v", actions)
		}
		docs := tg.callsFor("sendDocument")
		if len(docs) != 1 {
			t.Fatalf("expected 1 sendDocument call, got %d", len(docs))
		}
		if docs[0].DocumentFilename != "1984 Classic.epub" {
			t.Fatalf("unexpected sanitized filename %q", docs[0].DocumentFilename)
		}
		if docs[0].DocumentSize != int64(len(payload)) {
			t.Fatalf("unexpected uploaded size %d, want %d", docs[0].DocumentSize, len(payload))
		}
	})

	t.Run("exceeds size limit falls back to browser link", func(t *testing.T) {
		src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/epub+zip")
			big := append([]byte{0x50, 0x4B, 0x03, 0x04}, bytes.Repeat([]byte("A"), 2048)...)
			_, _ = w.Write(big)
		}))
		defer src.Close()

		tg := newFakeTGServer(t)
		h := NewHandler(nil, newStubUserStore(), slog.New(slog.NewTextHandler(io.Discard, nil)))
		h.httpClient = src.Client()
		h.epubMaxBytes = 1024

		epubURL := src.URL + "/huge.epub"
		sid := h.saveSession(1, domain.SearchResult{
			Query:   "War and Peace",
			Digital: []domain.DigitalBook{{Source: "gutenberg", Title: "War and Peace", EPUBURL: epubURL}},
		})

		h.handleDownloadCallback(context.Background(), tg.bot, &models.Update{
			CallbackQuery: &models.CallbackQuery{
				ID:   "cb-dl-big",
				From: models.User{ID: 1},
				Data: "dl:e:" + sid + ":0",
				Message: models.MaybeInaccessibleMessage{
					Message: &models.Message{ID: 11, Chat: models.Chat{ID: 100}},
				},
			},
		})

		if docs := tg.callsFor("sendDocument"); len(docs) != 0 {
			t.Fatalf("did not expect sendDocument for oversized file, got %+v", docs)
		}
		msgs := tg.callsFor("sendMessage")
		if len(msgs) != 1 || !strings.Contains(msgs[0].Text, "больше лимита") || !strings.Contains(msgs[0].Text, epubURL) || !strings.Contains(msgs[0].ReplyMarkup, epubURL) {
			t.Fatalf("expected size limit fallback with URL, got %+v", msgs)
		}
	})

	t.Run("HTML instead of ZIP/EPUB rejected with fallback link", func(t *testing.T) {
		for _, ct := range []string{"text/html; charset=utf-8", "application/epub+zip"} {
			src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", ct)
				_, _ = w.Write([]byte("<!DOCTYPE html><html><body>Rate limited</body></html>"))
			}))

			tg := newFakeTGServer(t)
			h := NewHandler(nil, newStubUserStore(), slog.New(slog.NewTextHandler(io.Discard, nil)))
			h.httpClient = src.Client()

			epubURL := src.URL + "/error.epub"
			sid := h.saveSession(1, domain.SearchResult{
				Query:   "Idiot",
				Digital: []domain.DigitalBook{{Source: "archive.org", Title: "Idiot", EPUBURL: epubURL}},
			})

			h.handleDownloadCallback(context.Background(), tg.bot, &models.Update{
				CallbackQuery: &models.CallbackQuery{
					ID:   "cb-dl-html",
					From: models.User{ID: 1},
					Data: "dl:e:" + sid + ":0",
					Message: models.MaybeInaccessibleMessage{
						Message: &models.Message{ID: 12, Chat: models.Chat{ID: 100}},
					},
				},
			})
			src.Close()

			if docs := tg.callsFor("sendDocument"); len(docs) != 0 {
				t.Fatalf("ct=%q: did not expect HTML payload sent as EPUB document", ct)
			}
			msgs := tg.callsFor("sendMessage")
			if len(msgs) != 1 || !strings.Contains(msgs[0].Text, "веб-страницу") || !strings.Contains(msgs[0].ReplyMarkup, epubURL) {
				t.Fatalf("ct=%q: expected invalid format fallback message, got %+v", ct, msgs)
			}
		}
	})

	t.Run("timeout falls back to browser link", func(t *testing.T) {
		done := make(chan struct{})
		src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-time.After(250 * time.Millisecond):
			case <-done:
			}
		}))
		defer close(done)
		defer src.Close()

		tg := newFakeTGServer(t)
		h := NewHandler(nil, newStubUserStore(), slog.New(slog.NewTextHandler(io.Discard, nil)))
		h.httpClient = src.Client()
		h.epubTimeout = 40 * time.Millisecond

		epubURL := src.URL + "/slow.epub"
		sid := h.saveSession(1, domain.SearchResult{
			Query:   "Slow Book",
			Digital: []domain.DigitalBook{{Source: "wikisource.ru", Title: "Slow Book", EPUBURL: epubURL}},
		})

		h.handleDownloadCallback(context.Background(), tg.bot, &models.Update{
			CallbackQuery: &models.CallbackQuery{
				ID:   "cb-dl-timeout",
				From: models.User{ID: 1},
				Data: "dl:e:" + sid + ":0",
				Message: models.MaybeInaccessibleMessage{
					Message: &models.Message{ID: 13, Chat: models.Chat{ID: 100}},
				},
			},
		})

		if docs := tg.callsFor("sendDocument"); len(docs) != 0 {
			t.Fatalf("did not expect sendDocument on timeout")
		}
		msgs := tg.callsFor("sendMessage")
		if len(msgs) != 1 || !strings.Contains(msgs[0].Text, "не успела отдать") || !strings.Contains(msgs[0].ReplyMarkup, epubURL) {
			t.Fatalf("expected timeout fallback message, got %+v", msgs)
		}
	})
}

func TestPriceSort_PreservedAcrossCityLangAndBack(t *testing.T) {
	tg := newFakeTGServer(t)
	h := NewHandler(nil, newStubUserStore(), slog.New(slog.NewTextHandler(io.Discard, nil)))

	res := domain.SearchResult{
		Query: "Мастер и Маргарита",
		Offers: []domain.BookOffer{
			{Source: "belkniga", Title: "Дорогое издание", PriceBYN: "29.00", URL: "https://b/0", Language: domain.LangRU},
			{Source: "chitatel", Title: "Без цены", PriceBYN: "", URL: "https://c/1", Language: domain.LangRU},
			{Source: "officeton", Title: "Дешевое издание", PriceBYN: "15.00", URL: "https://o/2", Language: domain.LangRU},
		},
	}
	sid := h.saveSession(1, res)

	msg := &models.Message{ID: 70, Chat: models.Chat{ID: 100}}
	clickList := func(id, data string) tgAPICall {
		h.handleListCallback(context.Background(), tg.bot, &models.Update{
			CallbackQuery: &models.CallbackQuery{
				ID:      id,
				From:    models.User{ID: 1},
				Data:    data,
				Message: models.MaybeInaccessibleMessage{Message: msg},
			},
		})
		edits := tg.callsFor("editMessageText")
		return edits[len(edits)-1]
	}

	// 1. Enable price sort -> cheapest (origIdx=2) becomes button #1.
	ed := clickList("cb-sort-p", "list:s:"+sid+":"+SortPrice)
	if !strings.Contains(ed.Text, "сначала дешёвые") {
		t.Fatalf("expected header to show price sort mode, got:\n%s", ed.Text)
	}
	if strings.Index(ed.Text, "Дешевое издание") > strings.Index(ed.Text, "Дорогое издание") ||
		strings.Index(ed.Text, "Дорогое издание") > strings.Index(ed.Text, "Без цены") {
		t.Fatalf("expected ascending price with missing last, got:\n%s", ed.Text)
	}
	if !strings.Contains(ed.ReplyMarkup, `"pick:o:`+sid+`:2"`) || !strings.Contains(ed.ReplyMarkup, "По релевантности") {
		t.Fatalf("expected cheapest offer picked first and toggle button flipped, got markup=%s", ed.ReplyMarkup)
	}
	// Verify button text "1" specifically maps to origIdx 2 before origIdx 0.
	if idxCheap, idxExp := strings.Index(ed.ReplyMarkup, `"pick:o:`+sid+`:2"`), strings.Index(ed.ReplyMarkup, `"pick:o:`+sid+`:0"`); idxCheap < 0 || idxExp < 0 || idxCheap > idxExp {
		t.Fatalf("expected button 1 -> origIdx 2 before button 2 -> origIdx 0, got %s", ed.ReplyMarkup)
	}

	// 2. City toggle preserves price sort.
	ed = clickList("cb-city", "list:c:"+sid+":b")
	if !strings.Contains(ed.Text, "сначала дешёвые") || strings.Index(ed.Text, "Дешевое издание") > strings.Index(ed.Text, "Дорогое издание") {
		t.Fatalf("expected price sort preserved after city toggle, got:\n%s", ed.Text)
	}

	// 3. Language toggle preserves price sort.
	ed = clickList("cb-lang", "list:l:"+sid+":a")
	if !strings.Contains(ed.Text, "сначала дешёвые") {
		t.Fatalf("expected price sort preserved after lang toggle, got:\n%s", ed.Text)
	}

	// 4. Back from detail card preserves price sort.
	ed = clickList("cb-back", "list:b:"+sid+":0:o")
	if !strings.Contains(ed.Text, "сначала дешёвые") || strings.Index(ed.Text, "Дешевое издание") > strings.Index(ed.Text, "Дорогое издание") {
		t.Fatalf("expected price sort preserved on back-to-list, got:\n%s", ed.Text)
	}

	// 5. Switch back to relevance.
	ed = clickList("cb-sort-r", "list:s:"+sid+":"+SortRelevance)
	if strings.Contains(ed.Text, "сначала дешёвые") || !strings.Contains(ed.ReplyMarkup, "Сначала дешёвые") {
		t.Fatalf("expected relevance sort restored, got text=%s markup=%s", ed.Text, ed.ReplyMarkup)
	}
}

func TestFallbackStoreButtons(t *testing.T) {
	const sid = "deadbeef"

	t.Run("empty offers and digitals includes OZ, Wildberries, Litres URLs", func(t *testing.T) {
		query := "Гарри Поттер & Философский камень"
		kb := searchListKeyboard(sid, domain.SearchResult{Query: query}, domain.CityMinsk, domain.LangAll, TabOffers, SortRelevance)
		assertKeyboardCallbacksValid(t, "emptyFallback", kb)
		if kb == nil || len(kb.InlineKeyboard) != 1 || len(kb.InlineKeyboard[0]) != 3 {
			t.Fatalf("expected single 3-button fallback row, got %+v", kb)
		}
		escaped := url.QueryEscape(query)
		row := kb.InlineKeyboard[0]
		want := []struct {
			text string
			url  string
		}{
			{"OZ.by ↗", "https://oz.by/search/?q=" + escaped},
			{"Wildberries ↗", "https://www.wildberries.by/catalog/0/search.aspx?search=" + escaped},
			{"Литрес ↗", "https://www.litres.ru/search/?q=" + escaped},
		}
		for i, w := range want {
			if row[i].Text != w.text || row[i].URL != w.url || row[i].CallbackData != "" {
				t.Fatalf("fallback[%d] = %+v, want text=%q url=%q", i, row[i], w.text, w.url)
			}
		}
	})

	t.Run("omitted when offers exist but hidden by EN filter", func(t *testing.T) {
		res := domain.SearchResult{
			Query:  "Идиот",
			Offers: []domain.BookOffer{{Source: "belkniga", Title: "Идиот", Language: domain.LangRU}},
		}
		kb := searchListKeyboard(sid, res, domain.CityMinsk, domain.LangEN, TabOffers, SortRelevance)
		assertKeyboardCallbacksValid(t, "enHidden", kb)
		for _, row := range kb.InlineKeyboard {
			for _, btn := range row {
				if strings.Contains(btn.URL, "oz.by") || strings.Contains(btn.URL, "wildberries.by") {
					t.Fatalf("did not expect fallback store URL when EN filter hid offers, got %+v", btn)
				}
			}
		}
	})

	t.Run("included on digital-only results when store offers are empty", func(t *testing.T) {
		res := domain.SearchResult{
			Query:   "Crime and Punishment",
			Digital: []domain.DigitalBook{{Source: "gutenberg", Title: "Crime and Punishment", Language: "en"}},
		}
		kb := searchListKeyboard(sid, res, domain.CityMinsk, domain.LangAll, TabDigital, SortRelevance)
		assertKeyboardCallbacksValid(t, "digitalOnlyFallback", kb)
		foundOZ := false
		for _, row := range kb.InlineKeyboard {
			for _, btn := range row {
				if btn.Text == "OZ.by ↗" && strings.Contains(btn.URL, "Crime+and+Punishment") {
					foundOZ = true
				}
			}
		}
		if !foundOZ {
			t.Fatalf("expected fallback store buttons when Offers is empty on digital-only results, got %+v", kb.InlineKeyboard)
		}
	})
}
