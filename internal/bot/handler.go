package bot

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"html"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	tgbot "github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/IvanNas-cmd/bookfinder-by/internal/domain"
)

const (
	maxSearchSessions     = 2000
	searchSessionTTL      = 2 * time.Hour
	inlineQueryTimeout    = 8 * time.Second
	typingRefreshInterval = 4 * time.Second
	maxCallbackDataBytes  = 64
	epubDownloadTimeout   = 15 * time.Second
	epubMaxFileBytes      = 20 << 20 // 20 MiB
	epubUserAgent         = "BookFinderBY/1.0 (+https://github.com/IvanNas-cmd/bookfinder-by)"
)

var (
	errEPUBTooLarge      = errors.New("epub exceeds size limit")
	errEPUBInvalidFormat = errors.New("payload is not an epub/zip")
)

// BookFinder is the search service interface consumed by the Telegram handler.
type BookFinder interface {
	Search(ctx context.Context, query string) (domain.SearchResult, error)
}

// UserStore persists user city preferences, language filter, and favorite books.
type UserStore interface {
	GetUserCity(ctx context.Context, userID int64) (string, error)
	SetUserCity(ctx context.Context, userID int64, city string) error
	GetUserLang(ctx context.Context, userID int64) (string, error)
	SetUserLang(ctx context.Context, userID int64, lang string) error
	AddFavorite(ctx context.Context, userID int64, title, url string) error
	ListFavorites(ctx context.Context, userID int64, limit int) ([]domain.FavoriteBook, error)
	DeleteFavorite(ctx context.Context, userID, favID int64) (bool, error)
}

type searchSession struct {
	userID  int64
	res     domain.SearchResult
	sortBy  string
	savedAt time.Time
}

// Handler wires Telegram updates to the BookFinder service and UserStore.
type Handler struct {
	finder       BookFinder
	store        UserStore
	limiter      *RateLimiter
	logger       *slog.Logger
	httpClient   *http.Client
	epubTimeout  time.Duration
	epubMaxBytes int64

	mu             sync.RWMutex
	sessions       map[string]searchSession
	maxSess        int
	sessTTL        time.Duration
	typingInterval time.Duration
}

// NewHandler creates a Telegram bot handler.
func NewHandler(finder BookFinder, store UserStore, logger *slog.Logger) *Handler {
	if logger == nil {
		logger = slog.Default()
	}
	return &Handler{
		finder:         finder,
		store:          store,
		limiter:        NewRateLimiter(2 * time.Second),
		logger:         logger,
		httpClient:     newEPUBHTTPClient(),
		epubTimeout:    epubDownloadTimeout,
		epubMaxBytes:   epubMaxFileBytes,
		sessions:       make(map[string]searchSession),
		maxSess:        maxSearchSessions,
		sessTTL:        searchSessionTTL,
		typingInterval: typingRefreshInterval,
	}
}

func newEPUBHTTPClient() *http.Client {
	return &http.Client{
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return errors.New("stopped after 10 redirects")
			}
			if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
				return fmt.Errorf("disallowed redirect scheme %q", req.URL.Scheme)
			}
			return nil
		},
	}
}

// Register attaches all command, text, and callback handlers to the Telegram bot instance.
func (h *Handler) Register(b *tgbot.Bot) {
	b.RegisterHandler(tgbot.HandlerTypeMessageText, "/start", tgbot.MatchTypePrefix, h.handleStart)
	b.RegisterHandler(tgbot.HandlerTypeMessageText, "/help", tgbot.MatchTypePrefix, h.handleStart)
	b.RegisterHandler(tgbot.HandlerTypeMessageText, "/city", tgbot.MatchTypePrefix, h.handleCity)
	b.RegisterHandler(tgbot.HandlerTypeMessageText, "/lang", tgbot.MatchTypePrefix, h.handleLang)
	b.RegisterHandler(tgbot.HandlerTypeMessageText, "/favorites", tgbot.MatchTypePrefix, h.handleFavorites)
	b.RegisterHandler(tgbot.HandlerTypeCallbackQueryData, "set:", tgbot.MatchTypePrefix, h.handleSettingsCallback)
	b.RegisterHandler(tgbot.HandlerTypeCallbackQueryData, "city:", tgbot.MatchTypePrefix, h.handleCityCallback)
	b.RegisterHandler(tgbot.HandlerTypeCallbackQueryData, "lang:", tgbot.MatchTypePrefix, h.handleLangCallback)
	b.RegisterHandler(tgbot.HandlerTypeCallbackQueryData, "list:", tgbot.MatchTypePrefix, h.handleListCallback)
	b.RegisterHandler(tgbot.HandlerTypeCallbackQueryData, "pick:", tgbot.MatchTypePrefix, h.handlePickCallback)
	b.RegisterHandler(tgbot.HandlerTypeCallbackQueryData, "dl:", tgbot.MatchTypePrefix, h.handleDownloadCallback)
	b.RegisterHandler(tgbot.HandlerTypeCallbackQueryData, "fav:", tgbot.MatchTypePrefix, h.handleFavoriteCallback)
	b.RegisterHandler(tgbot.HandlerTypeCallbackQueryData, "retry:", tgbot.MatchTypePrefix, h.handleRetryCallback)
	b.RegisterHandler(tgbot.HandlerTypeCallbackQueryData, "retryq:", tgbot.MatchTypePrefix, h.handleRetryCallback)
	b.RegisterHandler(tgbot.HandlerTypeCallbackQueryData, "demo:", tgbot.MatchTypePrefix, h.handleDemoCallback)
}

// RegisterCommands configures the native Telegram command menu.
func (h *Handler) RegisterCommands(ctx context.Context, b *tgbot.Bot) {
	_, err := b.SetMyCommands(ctx, &tgbot.SetMyCommandsParams{
		Commands: []models.BotCommand{
			{Command: "start", Description: "Начало работы и примеры поиска"},
			{Command: "lang", Description: "Язык: все или только оригиналы (EN)"},
			{Command: "city", Description: "Регион: Минск или вся Беларусь"},
			{Command: "favorites", Description: "Сохранённые книги"},
			{Command: "help", Description: "Справка по поиску"},
		},
	})
	if err != nil {
		h.logger.Warn("set bot commands failed", "err", err)
	}
}

// DefaultHandler processes plain book queries and inline mode queries (@botname query).
func (h *Handler) DefaultHandler(ctx context.Context, b *tgbot.Bot, update *models.Update) {
	if update.InlineQuery != nil {
		h.handleInlineQuery(ctx, b, update.InlineQuery)
		return
	}
	if update.Message == nil || update.Message.From == nil {
		return
	}
	raw := strings.TrimSpace(update.Message.Text)
	if raw == "" || strings.HasPrefix(raw, "/") {
		return
	}

	h.executeSearch(ctx, b, update.Message.From.ID, update.Message.Chat.ID, raw)
}

func (h *Handler) executeSearch(ctx context.Context, b *tgbot.Bot, userID, chatID int64, raw string) {
	query, validationMsg := ValidateQuery(raw)
	if validationMsg != "" {
		h.sendMsg(ctx, b, &tgbot.SendMessageParams{
			ChatID: chatID,
			Text:   validationMsg,
		})
		return
	}

	if !h.limiter.Allow(userID) {
		h.sendMsg(ctx, b, &tgbot.SendMessageParams{
			ChatID: chatID,
			Text:   "Подожди пару секунд перед следующим запросом.",
		})
		return
	}

	h.sendTyping(ctx, b, chatID)
	statusMsg := h.sendMsg(ctx, b, &tgbot.SendMessageParams{
		ChatID:    chatID,
		Text:      fmt.Sprintf("Ищу <b>%s</b> в магазинах и открытых библиотеках…", html.EscapeString(query)),
		ParseMode: models.ParseModeHTML,
	})
	statusMsgID := 0
	if statusMsg != nil {
		statusMsgID = statusMsg.ID
	}

	typingCtx, stopTyping := context.WithCancel(ctx)
	var typingWG sync.WaitGroup
	interval := h.typingInterval
	if interval <= 0 {
		interval = typingRefreshInterval
	}
	typingWG.Add(1)
	go func() {
		defer typingWG.Done()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-typingCtx.Done():
				return
			case <-ticker.C:
				h.sendTyping(typingCtx, b, chatID)
			}
		}
	}()

	city := h.getUserCity(ctx, userID)
	lang := h.getUserLang(ctx, userID)
	res, err := h.finder.Search(ctx, query)
	stopTyping()
	typingWG.Wait()

	if err != nil {
		h.logger.Error("search failed", "user_id", userID, "query", query, "err", err)
		errText := "Не удалось выполнить поиск. Попробуй повторить чуть позже."
		if statusMsgID > 0 && h.editMsg(ctx, b, &tgbot.EditMessageTextParams{
			ChatID:    chatID,
			MessageID: statusMsgID,
			Text:      errText,
		}) {
			return
		}
		h.sendMsg(ctx, b, &tgbot.SendMessageParams{
			ChatID: chatID,
			Text:   errText,
		})
		return
	}

	sid := h.saveSession(userID, res)
	offers, digitals := FilterResultByLang(res, lang)

	// Fast path: if exactly 1 offer matched and no separate digital choices, open its detail card immediately.
	if len(offers) == 1 && len(digitals) == 0 {
		showBack := len(res.Offers) > 1 || len(res.Digital) > 0
		h.sendOfferDetail(ctx, b, chatID, sid, offers[0].Index, res, city, showBack, statusMsgID)
		return
	}

	tab := DefaultSearchTab(res, lang)
	msg := FormatSearchListView(res, city, lang, tab, SortRelevance)
	kb := optionalMarkup(searchListKeyboard(sid, res, city, lang, tab, SortRelevance))
	if statusMsgID > 0 && h.editMsg(ctx, b, &tgbot.EditMessageTextParams{
		ChatID:             chatID,
		MessageID:          statusMsgID,
		Text:               msg,
		ParseMode:          models.ParseModeHTML,
		ReplyMarkup:        kb,
		LinkPreviewOptions: &models.LinkPreviewOptions{IsDisabled: tgbot.True()},
	}) {
		return
	}

	h.sendMsg(ctx, b, &tgbot.SendMessageParams{
		ChatID:             chatID,
		Text:               msg,
		ParseMode:          models.ParseModeHTML,
		ReplyMarkup:        kb,
		LinkPreviewOptions: &models.LinkPreviewOptions{IsDisabled: tgbot.True()},
	})
}

func (h *Handler) sendOfferDetail(
	ctx context.Context,
	b *tgbot.Bot,
	chatID int64,
	sid string,
	offerIdx int,
	res domain.SearchResult,
	city string,
	showBack bool,
	replaceMsgID int,
) {
	if offerIdx < 0 || offerIdx >= len(res.Offers) {
		return
	}
	offer := res.Offers[offerIdx]

	includeHeader := true
	photoMsgID := 0
	if offer.CoverURL != "" {
		caption := FormatOfferCaption(offer)
		photoMsg, photoErr := b.SendPhoto(ctx, &tgbot.SendPhotoParams{
			ChatID:    chatID,
			Photo:     &models.InputFileString{Data: offer.CoverURL},
			Caption:   caption,
			ParseMode: models.ParseModeHTML,
		})
		if photoErr != nil {
			h.logger.Warn("send cover photo failed, sending single text card", "url", offer.CoverURL, "err", photoErr)
		} else if photoMsg != nil {
			includeHeader = false
			photoMsgID = photoMsg.ID
		}
	}

	text := FormatOfferDetail(offer, city, includeHeader, res.FailedSources...)
	kb := offerDetailKeyboard(sid, offer, offerIdx, city, includeHeader, showBack, photoMsgID)

	if photoMsgID == 0 && replaceMsgID > 0 {
		if h.editMsg(ctx, b, &tgbot.EditMessageTextParams{
			ChatID:             chatID,
			MessageID:          replaceMsgID,
			Text:               text,
			ParseMode:          models.ParseModeHTML,
			ReplyMarkup:        kb,
			LinkPreviewOptions: &models.LinkPreviewOptions{IsDisabled: tgbot.True()},
		}) {
			return
		}
	}

	sent := h.sendMsg(ctx, b, &tgbot.SendMessageParams{
		ChatID:             chatID,
		Text:               text,
		ParseMode:          models.ParseModeHTML,
		ReplyMarkup:        kb,
		LinkPreviewOptions: &models.LinkPreviewOptions{IsDisabled: tgbot.True()},
	})
	if sent != nil && replaceMsgID > 0 {
		h.deleteMsg(ctx, b, chatID, replaceMsgID)
	}
}

func (h *Handler) handleInlineQuery(ctx context.Context, b *tgbot.Bot, iq *models.InlineQuery) {
	query, validationMsg := ValidateQuery(iq.Query)
	if validationMsg != "" {
		return
	}
	inlineCtx, cancel := context.WithTimeout(ctx, inlineQueryTimeout)
	defer cancel()

	res, err := h.finder.Search(inlineCtx, query)
	if err != nil {
		h.logger.Warn("inline search failed", "query", query, "err", err)
		return
	}

	var thumb string
	desc := "Найти в магазинах Минска и открытых библиотеках"
	if len(res.Offers) > 0 {
		thumb = res.Offers[0].CoverURL
		if res.Offers[0].PriceBYN != "" {
			desc = fmt.Sprintf("от %s BYN · %d предл. · %d эл. версий", res.Offers[0].PriceBYN, len(res.Offers), len(res.Digital))
		}
	}

	article := &models.InlineQueryResultArticle{
		ID:           "book-1",
		Title:        truncateUTF16(res.Query, 64),
		Description:  desc,
		ThumbnailURL: thumb,
		InputMessageContent: &models.InputTextMessageContent{
			MessageText:        FormatSearchResult(res, domain.CityMinsk),
			ParseMode:          models.ParseModeHTML,
			LinkPreviewOptions: &models.LinkPreviewOptions{IsDisabled: tgbot.True()},
		},
	}

	_, err = b.AnswerInlineQuery(ctx, &tgbot.AnswerInlineQueryParams{
		InlineQueryID: iq.ID,
		Results:       []models.InlineQueryResult{article},
		CacheTime:     120,
	})
	if err != nil {
		h.logger.Warn("answer inline query failed", "err", err)
	}
}

func (h *Handler) saveSession(userID int64, res domain.SearchResult) string {
	now := time.Now()
	h.mu.Lock()
	defer h.mu.Unlock()

	maxCap := h.maxSess
	if maxCap <= 0 {
		maxCap = maxSearchSessions
	}
	ttl := h.sessTTL
	if ttl <= 0 {
		ttl = searchSessionTTL
	}

	if len(h.sessions) >= maxCap {
		for id, sess := range h.sessions {
			if now.Sub(sess.savedAt) > ttl {
				delete(h.sessions, id)
			}
		}
		for len(h.sessions) >= maxCap {
			var oldestID string
			var oldestTS time.Time
			first := true
			for id, sess := range h.sessions {
				if first || sess.savedAt.Before(oldestTS) {
					oldestID = id
					oldestTS = sess.savedAt
					first = false
				}
			}
			if first {
				break
			}
			delete(h.sessions, oldestID)
		}
	}

	sid := newSessionID()
	for _, dup := h.sessions[sid]; dup; _, dup = h.sessions[sid] {
		sid = newSessionID()
	}
	h.sessions[sid] = searchSession{
		userID:  userID,
		res:     res,
		sortBy:  SortRelevance,
		savedAt: now,
	}
	return sid
}

func (h *Handler) getSession(userID int64, sid string) (domain.SearchResult, bool) {
	res, _, ok := h.getSessionState(userID, sid)
	return res, ok
}

func (h *Handler) getSessionState(userID int64, sid string) (domain.SearchResult, string, bool) {
	if sid == "" {
		return domain.SearchResult{}, SortRelevance, false
	}
	ttl := h.sessTTL
	if ttl <= 0 {
		ttl = searchSessionTTL
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	sess, ok := h.sessions[sid]
	if !ok || sess.userID != userID || time.Since(sess.savedAt) > ttl {
		return domain.SearchResult{}, SortRelevance, false
	}
	return sess.res, normalizeSortBy(sess.sortBy), true
}

func (h *Handler) setSessionSort(userID int64, sid, sortBy string) (domain.SearchResult, string, bool) {
	if sid == "" {
		return domain.SearchResult{}, SortRelevance, false
	}
	ttl := h.sessTTL
	if ttl <= 0 {
		ttl = searchSessionTTL
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	sess, ok := h.sessions[sid]
	if !ok || sess.userID != userID || time.Since(sess.savedAt) > ttl {
		return domain.SearchResult{}, SortRelevance, false
	}
	sess.sortBy = normalizeSortBy(sortBy)
	h.sessions[sid] = sess
	return sess.res, sess.sortBy, true
}

func newSessionID() string {
	var buf [4]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return fmt.Sprintf("%08x", uint32(time.Now().UnixNano()))
	}
	return hex.EncodeToString(buf[:])
}

func (h *Handler) handleStart(ctx context.Context, b *tgbot.Bot, update *models.Update) {
	if update.Message == nil || update.Message.From == nil {
		return
	}
	city := h.getUserCity(ctx, update.Message.From.ID)
	lang := h.getUserLang(ctx, update.Message.From.ID)

	h.sendMsg(ctx, b, &tgbot.SendMessageParams{
		ChatID:      update.Message.Chat.ID,
		Text:        welcomeText(city, lang),
		ParseMode:   models.ParseModeHTML,
		ReplyMarkup: startKeyboard(city, lang),
	})
}

func (h *Handler) handleCity(ctx context.Context, b *tgbot.Bot, update *models.Update) {
	if update.Message == nil || update.Message.From == nil {
		return
	}
	city := h.getUserCity(ctx, update.Message.From.ID)
	h.sendMsg(ctx, b, &tgbot.SendMessageParams{
		ChatID:      update.Message.Chat.ID,
		Text:        fmt.Sprintf("Текущий регион поиска магазинов: <b>%s</b>.\nВыбери нужный:", cityLabel(city)),
		ParseMode:   models.ParseModeHTML,
		ReplyMarkup: cityKeyboard(city),
	})
}

func (h *Handler) handleLang(ctx context.Context, b *tgbot.Bot, update *models.Update) {
	if update.Message == nil || update.Message.From == nil {
		return
	}
	lang := h.getUserLang(ctx, update.Message.From.ID)
	h.sendMsg(ctx, b, &tgbot.SendMessageParams{
		ChatID:      update.Message.Chat.ID,
		Text:        fmt.Sprintf("Текущий фильтр языка: <b>%s</b>.\nВыбери режим:", langFilterLabel(lang)),
		ParseMode:   models.ParseModeHTML,
		ReplyMarkup: langKeyboard(lang),
	})
}

func (h *Handler) handleFavorites(ctx context.Context, b *tgbot.Bot, update *models.Update) {
	if update.Message == nil || update.Message.From == nil {
		return
	}
	favs, err := h.store.ListFavorites(ctx, update.Message.From.ID, 20)
	if err != nil {
		h.logger.Error("list favorites failed", "user_id", update.Message.From.ID, "err", err)
		h.sendMsg(ctx, b, &tgbot.SendMessageParams{
			ChatID: update.Message.Chat.ID,
			Text:   "Не удалось загрузить избранное. Попробуй позже.",
		})
		return
	}
	if len(favs) == 0 {
		h.sendMsg(ctx, b, &tgbot.SendMessageParams{
			ChatID: update.Message.Chat.ID,
			Text:   "В избранном пока пусто. Открой любую книгу и нажми «В избранное».",
		})
		return
	}
	text, shown := FormatFavoritesList(favs)
	h.sendMsg(ctx, b, &tgbot.SendMessageParams{
		ChatID:             update.Message.Chat.ID,
		Text:               text,
		ParseMode:          models.ParseModeHTML,
		ReplyMarkup:        optionalMarkup(favoritesKeyboard(shown)),
		LinkPreviewOptions: &models.LinkPreviewOptions{IsDisabled: tgbot.True()},
	})
}

func (h *Handler) handleSettingsCallback(ctx context.Context, b *tgbot.Bot, update *models.Update) {
	if update.CallbackQuery == nil {
		return
	}
	cb := update.CallbackQuery

	switch {
	case strings.HasPrefix(cb.Data, "set:c:"):
		parts := strings.Split(strings.TrimPrefix(cb.Data, "set:c:"), ":")
		if len(parts) != 2 {
			h.answerCB(ctx, b, cb.ID, "Некорректная кнопка.", false)
			return
		}
		screen := parts[0]
		targetCity := decodeCityCode(parts[1])
		if err := h.store.SetUserCity(ctx, cb.From.ID, targetCity); err != nil {
			h.logger.Warn("set user city failed", "user_id", cb.From.ID, "err", err)
		}
		h.answerCB(ctx, b, cb.ID, "Регион обновлён", false)
		if cb.Message.Message == nil {
			return
		}
		if screen == "s" {
			lang := h.getUserLang(ctx, cb.From.ID)
			h.editMsg(ctx, b, &tgbot.EditMessageTextParams{
				ChatID:      cb.Message.Message.Chat.ID,
				MessageID:   cb.Message.Message.ID,
				Text:        welcomeText(targetCity, lang),
				ParseMode:   models.ParseModeHTML,
				ReplyMarkup: startKeyboard(targetCity, lang),
			})
			return
		}
		h.editMsg(ctx, b, &tgbot.EditMessageTextParams{
			ChatID:      cb.Message.Message.Chat.ID,
			MessageID:   cb.Message.Message.ID,
			Text:        fmt.Sprintf("Текущий регион поиска магазинов: <b>%s</b>.\nВыбери нужный:", cityLabel(targetCity)),
			ParseMode:   models.ParseModeHTML,
			ReplyMarkup: cityKeyboard(targetCity),
		})

	case strings.HasPrefix(cb.Data, "set:l:"):
		parts := strings.Split(strings.TrimPrefix(cb.Data, "set:l:"), ":")
		if len(parts) != 2 {
			h.answerCB(ctx, b, cb.ID, "Некорректная кнопка.", false)
			return
		}
		screen := parts[0]
		targetLang := decodeLangCode(parts[1])
		if err := h.store.SetUserLang(ctx, cb.From.ID, targetLang); err != nil {
			h.logger.Warn("set user lang failed", "user_id", cb.From.ID, "err", err)
		}
		h.answerCB(ctx, b, cb.ID, "Фильтр языка обновлён", false)
		if cb.Message.Message == nil {
			return
		}
		if screen == "s" {
			city := h.getUserCity(ctx, cb.From.ID)
			h.editMsg(ctx, b, &tgbot.EditMessageTextParams{
				ChatID:      cb.Message.Message.Chat.ID,
				MessageID:   cb.Message.Message.ID,
				Text:        welcomeText(city, targetLang),
				ParseMode:   models.ParseModeHTML,
				ReplyMarkup: startKeyboard(city, targetLang),
			})
			return
		}
		h.editMsg(ctx, b, &tgbot.EditMessageTextParams{
			ChatID:      cb.Message.Message.Chat.ID,
			MessageID:   cb.Message.Message.ID,
			Text:        fmt.Sprintf("Текущий фильтр языка: <b>%s</b>.\nВыбери режим:", langFilterLabel(targetLang)),
			ParseMode:   models.ParseModeHTML,
			ReplyMarkup: langKeyboard(targetLang),
		})

	default:
		h.answerCB(ctx, b, cb.ID, "Неизвестная настройка.", false)
	}
}

func (h *Handler) handleCityCallback(ctx context.Context, b *tgbot.Bot, update *models.Update) {
	if update.CallbackQuery == nil {
		return
	}
	cb := update.CallbackQuery
	targetCity := decodeCityCode(strings.TrimPrefix(cb.Data, "city:"))
	if err := h.store.SetUserCity(ctx, cb.From.ID, targetCity); err != nil {
		h.logger.Warn("set user city failed", "user_id", cb.From.ID, "err", err)
	}
	h.answerCB(ctx, b, cb.ID, "Регион обновлён", false)

	if cb.Message.Message != nil {
		h.editMsg(ctx, b, &tgbot.EditMessageTextParams{
			ChatID:      cb.Message.Message.Chat.ID,
			MessageID:   cb.Message.Message.ID,
			Text:        fmt.Sprintf("Текущий регион поиска магазинов: <b>%s</b>.\nВыбери нужный:", cityLabel(targetCity)),
			ParseMode:   models.ParseModeHTML,
			ReplyMarkup: cityKeyboard(targetCity),
		})
	}
}

func (h *Handler) handleLangCallback(ctx context.Context, b *tgbot.Bot, update *models.Update) {
	if update.CallbackQuery == nil {
		return
	}
	cb := update.CallbackQuery
	targetLang := decodeLangCode(strings.TrimPrefix(cb.Data, "lang:"))
	if err := h.store.SetUserLang(ctx, cb.From.ID, targetLang); err != nil {
		h.logger.Warn("set user lang failed", "user_id", cb.From.ID, "err", err)
	}
	h.answerCB(ctx, b, cb.ID, "Фильтр языка обновлён", false)

	if cb.Message.Message != nil {
		h.editMsg(ctx, b, &tgbot.EditMessageTextParams{
			ChatID:      cb.Message.Message.Chat.ID,
			MessageID:   cb.Message.Message.ID,
			Text:        fmt.Sprintf("Текущий фильтр языка: <b>%s</b>.\nВыбери режим:", langFilterLabel(targetLang)),
			ParseMode:   models.ParseModeHTML,
			ReplyMarkup: langKeyboard(targetLang),
		})
	}
}

func (h *Handler) handleListCallback(ctx context.Context, b *tgbot.Bot, update *models.Update) {
	if update.CallbackQuery == nil {
		return
	}
	cb := update.CallbackQuery
	if cb.Message.Message == nil {
		h.answerCB(ctx, b, cb.ID, "Сообщение устарело — введи название книги ещё раз.", true)
		return
	}
	chatID := cb.Message.Message.Chat.ID
	msgID := cb.Message.Message.ID

	switch {
	case strings.HasPrefix(cb.Data, "list:t:"):
		parts := strings.Split(strings.TrimPrefix(cb.Data, "list:t:"), ":")
		if len(parts) != 2 {
			h.answerCB(ctx, b, cb.ID, "Некорректная кнопка.", false)
			return
		}
		sid := parts[0]
		tab := TabOffers
		if parts[1] == TabDigital {
			tab = TabDigital
		}
		res, sortBy, found := h.getSessionState(cb.From.ID, sid)
		if !found {
			h.handleExpiredCallback(ctx, b, cb, true)
			return
		}
		h.answerCB(ctx, b, cb.ID, "", false)
		city := h.getUserCity(ctx, cb.From.ID)
		lang := h.getUserLang(ctx, cb.From.ID)
		h.editSearchList(ctx, b, chatID, msgID, sid, res, city, lang, tab, sortBy)

	case strings.HasPrefix(cb.Data, "list:b:"):
		parts := strings.Split(strings.TrimPrefix(cb.Data, "list:b:"), ":")
		if len(parts) != 2 && len(parts) != 3 {
			h.answerCB(ctx, b, cb.ID, "Некорректная кнопка.", false)
			return
		}
		sid := parts[0]
		photoMsgID, err := strconv.Atoi(parts[1])
		if err != nil {
			h.answerCB(ctx, b, cb.ID, "Некорректная кнопка.", false)
			return
		}
		res, sortBy, found := h.getSessionState(cb.From.ID, sid)
		if !found {
			h.handleExpiredCallback(ctx, b, cb, false)
			return
		}
		h.answerCB(ctx, b, cb.ID, "", false)
		if photoMsgID > 0 {
			h.deleteMsg(ctx, b, chatID, photoMsgID)
		}
		city := h.getUserCity(ctx, cb.From.ID)
		lang := h.getUserLang(ctx, cb.From.ID)
		tab := DefaultSearchTab(res, lang)
		if len(parts) == 3 {
			if parts[2] == TabDigital {
				tab = TabDigital
			} else {
				tab = TabOffers
			}
		}
		h.editSearchList(ctx, b, chatID, msgID, sid, res, city, lang, tab, sortBy)

	case strings.HasPrefix(cb.Data, "list:c:"):
		parts := strings.Split(strings.TrimPrefix(cb.Data, "list:c:"), ":")
		if len(parts) != 2 {
			h.answerCB(ctx, b, cb.ID, "Некорректная кнопка.", false)
			return
		}
		sid := parts[0]
		targetCity := decodeCityCode(parts[1])
		if err := h.store.SetUserCity(ctx, cb.From.ID, targetCity); err != nil {
			h.logger.Warn("set user city failed", "user_id", cb.From.ID, "err", err)
		}
		res, sortBy, found := h.getSessionState(cb.From.ID, sid)
		if !found {
			h.handleExpiredCallback(ctx, b, cb, true)
			return
		}
		h.answerCB(ctx, b, cb.ID, "Регион обновлён", false)
		lang := h.getUserLang(ctx, cb.From.ID)
		tab := DefaultSearchTab(res, lang)
		h.editSearchList(ctx, b, chatID, msgID, sid, res, targetCity, lang, tab, sortBy)

	case strings.HasPrefix(cb.Data, "list:l:"):
		parts := strings.Split(strings.TrimPrefix(cb.Data, "list:l:"), ":")
		if len(parts) != 2 {
			h.answerCB(ctx, b, cb.ID, "Некорректная кнопка.", false)
			return
		}
		sid := parts[0]
		targetLang := decodeLangCode(parts[1])
		if err := h.store.SetUserLang(ctx, cb.From.ID, targetLang); err != nil {
			h.logger.Warn("set user lang failed", "user_id", cb.From.ID, "err", err)
		}
		res, sortBy, found := h.getSessionState(cb.From.ID, sid)
		if !found {
			h.handleExpiredCallback(ctx, b, cb, true)
			return
		}
		h.answerCB(ctx, b, cb.ID, "Фильтр языка обновлён", false)
		city := h.getUserCity(ctx, cb.From.ID)
		tab := DefaultSearchTab(res, targetLang)
		h.editSearchList(ctx, b, chatID, msgID, sid, res, city, targetLang, tab, sortBy)

	case strings.HasPrefix(cb.Data, "list:s:"):
		parts := strings.Split(strings.TrimPrefix(cb.Data, "list:s:"), ":")
		if len(parts) != 2 || (parts[1] != SortPrice && parts[1] != SortRelevance) {
			h.answerCB(ctx, b, cb.ID, "Некорректная кнопка.", false)
			return
		}
		sid := parts[0]
		res, sortBy, found := h.setSessionSort(cb.From.ID, sid, parts[1])
		if !found {
			h.handleExpiredCallback(ctx, b, cb, true)
			return
		}
		notice := "Сортировка: по релевантности"
		if sortBy == SortPrice {
			notice = "Сортировка: сначала дешёвые"
		}
		h.answerCB(ctx, b, cb.ID, notice, false)
		city := h.getUserCity(ctx, cb.From.ID)
		lang := h.getUserLang(ctx, cb.From.ID)
		h.editSearchList(ctx, b, chatID, msgID, sid, res, city, lang, TabOffers, sortBy)

	default:
		h.handleExpiredCallback(ctx, b, cb, false)
	}
}

func (h *Handler) editSearchList(
	ctx context.Context,
	b *tgbot.Bot,
	chatID int64,
	msgID int,
	sid string,
	res domain.SearchResult,
	city string,
	lang string,
	tab string,
	sortBy string,
) {
	h.editMsg(ctx, b, &tgbot.EditMessageTextParams{
		ChatID:             chatID,
		MessageID:          msgID,
		Text:               FormatSearchListView(res, city, lang, tab, sortBy),
		ParseMode:          models.ParseModeHTML,
		ReplyMarkup:        optionalMarkup(searchListKeyboard(sid, res, city, lang, tab, sortBy)),
		LinkPreviewOptions: &models.LinkPreviewOptions{IsDisabled: tgbot.True()},
	})
}

func (h *Handler) handlePickCallback(ctx context.Context, b *tgbot.Bot, update *models.Update) {
	if update.CallbackQuery == nil {
		return
	}
	cb := update.CallbackQuery
	if cb.Message.Message == nil {
		h.answerCB(ctx, b, cb.ID, "Сообщение устарело — введи название книги ещё раз.", true)
		return
	}
	chatID := cb.Message.Message.Chat.ID
	msgID := cb.Message.Message.ID

	switch {
	case strings.HasPrefix(cb.Data, "pick:o:"):
		sid, idx, ok := parseSIDIndex(strings.TrimPrefix(cb.Data, "pick:o:"))
		if !ok {
			h.answerCB(ctx, b, cb.ID, "Некорректная кнопка.", false)
			return
		}
		res, found := h.getSession(cb.From.ID, sid)
		if !found {
			h.handleExpiredCallback(ctx, b, cb, true)
			return
		}
		if idx < 0 || idx >= len(res.Offers) {
			h.answerCB(ctx, b, cb.ID, "Издание не найдено.", false)
			return
		}
		h.answerCB(ctx, b, cb.ID, "", false)
		city := h.getUserCity(ctx, cb.From.ID)
		h.sendOfferDetail(ctx, b, chatID, sid, idx, res, city, true, msgID)

	case strings.HasPrefix(cb.Data, "pick:d:"):
		sid, idx, ok := parseSIDIndex(strings.TrimPrefix(cb.Data, "pick:d:"))
		if !ok {
			h.answerCB(ctx, b, cb.ID, "Некорректная кнопка.", false)
			return
		}
		res, found := h.getSession(cb.From.ID, sid)
		if !found {
			h.handleExpiredCallback(ctx, b, cb, true)
			return
		}
		if idx < 0 || idx >= len(res.Digital) {
			h.answerCB(ctx, b, cb.ID, "Издание не найдено.", false)
			return
		}
		h.answerCB(ctx, b, cb.ID, "", false)
		h.editMsg(ctx, b, &tgbot.EditMessageTextParams{
			ChatID:             chatID,
			MessageID:          msgID,
			Text:               FormatDigitalDetail(res.Digital[idx], res.FailedSources...),
			ParseMode:          models.ParseModeHTML,
			ReplyMarkup:        digitalDetailKeyboard(sid, res.Digital[idx], idx),
			LinkPreviewOptions: &models.LinkPreviewOptions{IsDisabled: tgbot.True()},
		})

	case strings.HasPrefix(cb.Data, "pick:c:"):
		// pick:c:<sid>:<m|b>:<idx>:<hdr>:<back>:<photoID>
		parts := strings.Split(strings.TrimPrefix(cb.Data, "pick:c:"), ":")
		if len(parts) != 6 {
			h.answerCB(ctx, b, cb.ID, "Некорректная кнопка.", false)
			return
		}
		sid := parts[0]
		targetCity := decodeCityCode(parts[1])
		idx, err1 := strconv.Atoi(parts[2])
		includeHeader := parts[3] == "1"
		showBack := parts[4] == "1"
		photoMsgID, err2 := strconv.Atoi(parts[5])
		if err1 != nil || err2 != nil {
			h.answerCB(ctx, b, cb.ID, "Некорректная кнопка.", false)
			return
		}
		res, found := h.getSession(cb.From.ID, sid)
		if !found {
			h.handleExpiredCallback(ctx, b, cb, false)
			return
		}
		if idx < 0 || idx >= len(res.Offers) {
			h.answerCB(ctx, b, cb.ID, "Издание не найдено.", false)
			return
		}
		if err := h.store.SetUserCity(ctx, cb.From.ID, targetCity); err != nil {
			h.logger.Warn("set user city failed", "user_id", cb.From.ID, "err", err)
		}
		h.answerCB(ctx, b, cb.ID, "Регион обновлён", false)
		h.editMsg(ctx, b, &tgbot.EditMessageTextParams{
			ChatID:             chatID,
			MessageID:          msgID,
			Text:               FormatOfferDetail(res.Offers[idx], targetCity, includeHeader, res.FailedSources...),
			ParseMode:          models.ParseModeHTML,
			ReplyMarkup:        offerDetailKeyboard(sid, res.Offers[idx], idx, targetCity, includeHeader, showBack, photoMsgID),
			LinkPreviewOptions: &models.LinkPreviewOptions{IsDisabled: tgbot.True()},
		})

	default:
		h.handleExpiredCallback(ctx, b, cb, false)
	}
}

func (h *Handler) handleFavoriteCallback(ctx context.Context, b *tgbot.Bot, update *models.Update) {
	if update.CallbackQuery == nil {
		return
	}
	cb := update.CallbackQuery

	if strings.HasPrefix(cb.Data, "fav:del:") {
		favID, err := strconv.ParseInt(strings.TrimPrefix(cb.Data, "fav:del:"), 10, 64)
		if err != nil || favID <= 0 {
			h.answerCB(ctx, b, cb.ID, "Некорректная кнопка.", false)
			return
		}
		deleted, err := h.store.DeleteFavorite(ctx, cb.From.ID, favID)
		if err != nil {
			h.logger.Error("delete favorite failed", "user_id", cb.From.ID, "fav_id", favID, "err", err)
			h.answerCB(ctx, b, cb.ID, "Не удалось удалить из избранного. Попробуй позже.", true)
			return
		}
		notice := "Удалено из избранного"
		if !deleted {
			notice = "Уже удалено"
		}
		h.answerCB(ctx, b, cb.ID, notice, false)

		if cb.Message.Message == nil {
			return
		}
		favs, err := h.store.ListFavorites(ctx, cb.From.ID, 20)
		if err != nil {
			h.logger.Error("list favorites after delete failed", "user_id", cb.From.ID, "err", err)
			return
		}
		if len(favs) == 0 {
			h.editMsg(ctx, b, &tgbot.EditMessageTextParams{
				ChatID:      cb.Message.Message.Chat.ID,
				MessageID:   cb.Message.Message.ID,
				Text:        "В избранном пока пусто. Открой любую книгу и нажми «В избранное».",
				ReplyMarkup: &models.InlineKeyboardMarkup{InlineKeyboard: [][]models.InlineKeyboardButton{}},
			})
			return
		}
		text, shown := FormatFavoritesList(favs)
		h.editMsg(ctx, b, &tgbot.EditMessageTextParams{
			ChatID:             cb.Message.Message.Chat.ID,
			MessageID:          cb.Message.Message.ID,
			Text:               text,
			ParseMode:          models.ParseModeHTML,
			ReplyMarkup:        optionalMarkup(favoritesKeyboard(shown)),
			LinkPreviewOptions: &models.LinkPreviewOptions{IsDisabled: tgbot.True()},
		})
		return
	}

	var title, link string
	switch {
	case strings.HasPrefix(cb.Data, "fav:o:"):
		sid, idx, ok := parseSIDIndex(strings.TrimPrefix(cb.Data, "fav:o:"))
		if !ok {
			h.answerCB(ctx, b, cb.ID, "Кнопка устарела — введи название книги ещё раз.", false)
			return
		}
		res, found := h.getSession(cb.From.ID, sid)
		if !found {
			h.handleExpiredCallback(ctx, b, cb, false)
			return
		}
		if idx >= 0 && idx < len(res.Offers) {
			title, link = cleanDisplayTitle(res.Offers[idx].Title), res.Offers[idx].URL
		}

	case strings.HasPrefix(cb.Data, "fav:d:"):
		sid, idx, ok := parseSIDIndex(strings.TrimPrefix(cb.Data, "fav:d:"))
		if !ok {
			h.answerCB(ctx, b, cb.ID, "Кнопка устарела — введи название книги ещё раз.", false)
			return
		}
		res, found := h.getSession(cb.From.ID, sid)
		if !found {
			h.handleExpiredCallback(ctx, b, cb, false)
			return
		}
		if idx >= 0 && idx < len(res.Digital) {
			d := res.Digital[idx]
			title = cleanDisplayTitle(d.Title)
			link = d.PDFURL
			if link == "" {
				link = d.EPUBURL
			}
			if link == "" {
				link = d.ReaderURL
			}
		}

	default:
		h.answerCB(ctx, b, cb.ID, "Кнопка устарела — введи название книги ещё раз.", false)
		return
	}

	if link == "" {
		h.answerCB(ctx, b, cb.ID, "Нечего сохранять.", false)
		return
	}

	if err := h.store.AddFavorite(ctx, cb.From.ID, title, link); err != nil {
		h.logger.Error("add favorite failed", "user_id", cb.From.ID, "err", err)
		h.answerCB(ctx, b, cb.ID, "Не удалось сохранить, попробуй позже.", true)
		return
	}
	h.answerCB(ctx, b, cb.ID, "Сохранено в /favorites", false)
}

func (h *Handler) handleDownloadCallback(ctx context.Context, b *tgbot.Bot, update *models.Update) {
	if update.CallbackQuery == nil {
		return
	}
	cb := update.CallbackQuery
	if cb.Message.Message == nil {
		h.answerCB(ctx, b, cb.ID, "Сообщение устарело — введи название книги ещё раз.", true)
		return
	}
	if !strings.HasPrefix(cb.Data, "dl:e:") {
		h.answerCB(ctx, b, cb.ID, "Некорректная кнопка.", false)
		return
	}
	sid, idx, ok := parseSIDIndex(strings.TrimPrefix(cb.Data, "dl:e:"))
	if !ok {
		h.answerCB(ctx, b, cb.ID, "Некорректная кнопка.", false)
		return
	}
	res, found := h.getSession(cb.From.ID, sid)
	if !found {
		h.handleExpiredCallback(ctx, b, cb, false)
		return
	}
	if idx < 0 || idx >= len(res.Digital) || !isSafeHTTPURL(res.Digital[idx].EPUBURL) {
		h.answerCB(ctx, b, cb.ID, "Ссылка на EPUB недоступна.", false)
		return
	}

	d := res.Digital[idx]
	chatID := cb.Message.Message.Chat.ID
	h.answerCB(ctx, b, cb.ID, "Загружаю EPUB…", false)
	h.sendChatAction(ctx, b, chatID, models.ChatActionUploadDocument)

	data, err := h.downloadEPUB(ctx, d.EPUBURL)
	if err != nil {
		h.logger.Warn("download epub failed", "user_id", cb.From.ID, "url", d.EPUBURL, "err", err)
		h.sendEPUBFallback(ctx, b, chatID, d, err)
		return
	}

	filename := sanitizeEPUBFilename(d.Title)
	caption := fmt.Sprintf("<b>%s</b>", html.EscapeString(truncateUTF16(cleanDisplayTitle(d.Title), 160)))
	if d.Author != "" {
		caption += "\n" + html.EscapeString(truncateUTF16(d.Author, 80))
	}

	_, sendErr := b.SendDocument(ctx, &tgbot.SendDocumentParams{
		ChatID: chatID,
		Document: &models.InputFileUpload{
			Filename: filename,
			Data:     bytes.NewReader(data),
		},
		Caption:   caption,
		ParseMode: models.ParseModeHTML,
	})
	if sendErr != nil {
		h.logger.Warn("telegram sendDocument failed", "chat_id", chatID, "filename", filename, "err", sendErr)
		h.sendEPUBFallback(ctx, b, chatID, d, sendErr)
	}
}

func (h *Handler) downloadEPUB(ctx context.Context, rawURL string) ([]byte, error) {
	timeout := h.epubTimeout
	if timeout <= 0 {
		timeout = epubDownloadTimeout
	}
	maxBytes := h.epubMaxBytes
	if maxBytes <= 0 {
		maxBytes = epubMaxFileBytes
	}
	client := h.httpClient
	if client == nil {
		client = newEPUBHTTPClient()
	}

	dlCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(dlCtx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", epubUserAgent)

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() {
		if closeErr := resp.Body.Close(); closeErr != nil {
			h.logger.Warn("close epub response body failed", "url", rawURL, "err", closeErr)
		}
	}()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unexpected status %d", resp.StatusCode)
	}
	if resp.ContentLength > maxBytes {
		return nil, errEPUBTooLarge
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, errEPUBTooLarge
	}
	if !isValidEPUBPayload(resp.Header.Get("Content-Type"), data) {
		return nil, errEPUBInvalidFormat
	}
	return data, nil
}

func isValidEPUBPayload(contentType string, data []byte) bool {
	if len(data) == 0 {
		return false
	}
	head := strings.ToLower(strings.TrimSpace(string(data[:min(len(data), 512)])))
	if strings.HasPrefix(head, "<!doctype") ||
		strings.HasPrefix(head, "<html") ||
		strings.HasPrefix(head, "<head") ||
		strings.HasPrefix(head, "<body") ||
		strings.Contains(head, "<html") {
		return false
	}
	if bytes.HasPrefix(data, []byte{0x50, 0x4B, 0x03, 0x04}) {
		return true
	}
	if mediaType, _, err := mime.ParseMediaType(contentType); err == nil && strings.EqualFold(mediaType, "application/epub+zip") {
		return true
	}
	return false
}

func (h *Handler) sendEPUBFallback(ctx context.Context, b *tgbot.Bot, chatID int64, d domain.DigitalBook, err error) {
	reason := "Не удалось автоматически загрузить файл EPUB."
	var netErr net.Error
	switch {
	case errors.Is(err, errEPUBTooLarge):
		reason = "Файл EPUB больше лимита бота (20 МБ)."
	case errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &netErr) && netErr.Timeout()):
		reason = "Библиотека не успела отдать EPUB за 15 секунд."
	case errors.Is(err, errEPUBInvalidFormat):
		reason = "Источник вернул веб-страницу вместо готового EPUB-файла."
	}

	text := fmt.Sprintf("%s\n\nОткрой и скачай файл напрямую в браузере:\n<a href=\"%s\">%s</a>",
		html.EscapeString(reason),
		html.EscapeString(d.EPUBURL),
		html.EscapeString(truncateUTF16(cleanDisplayTitle(d.Title), 80)+".epub"),
	)
	var kb models.ReplyMarkup
	if isSafeHTTPURL(d.EPUBURL) {
		kb = &models.InlineKeyboardMarkup{
			InlineKeyboard: [][]models.InlineKeyboardButton{{
				{Text: "Скачать EPUB в браузере ↗", URL: d.EPUBURL},
			}},
		}
	}
	h.sendMsg(ctx, b, &tgbot.SendMessageParams{
		ChatID:             chatID,
		Text:               text,
		ParseMode:          models.ParseModeHTML,
		ReplyMarkup:        kb,
		LinkPreviewOptions: &models.LinkPreviewOptions{IsDisabled: tgbot.True()},
	})
}

func (h *Handler) handleRetryCallback(ctx context.Context, b *tgbot.Bot, update *models.Update) {
	if update.CallbackQuery == nil {
		return
	}
	cb := update.CallbackQuery
	if cb.Message.Message == nil {
		h.answerCB(ctx, b, cb.ID, "Сообщение устарело — введи название книги ещё раз.", true)
		return
	}
	chatID := cb.Message.Message.Chat.ID

	switch {
	case strings.HasPrefix(cb.Data, "retry:"):
		sid := strings.TrimPrefix(cb.Data, "retry:")
		res, found := h.getSession(cb.From.ID, sid)
		if !found {
			h.handleExpiredCallback(ctx, b, cb, true)
			return
		}
		h.answerCB(ctx, b, cb.ID, "Повторяю поиск…", false)
		h.executeSearch(ctx, b, cb.From.ID, chatID, res.Query)

	case strings.HasPrefix(cb.Data, "retryq:"):
		query := strings.TrimPrefix(cb.Data, "retryq:")
		h.answerCB(ctx, b, cb.ID, "Повторяю поиск…", false)
		h.executeSearch(ctx, b, cb.From.ID, chatID, query)

	default:
		h.answerCB(ctx, b, cb.ID, "Некорректная кнопка.", false)
	}
}

func (h *Handler) handleDemoCallback(ctx context.Context, b *tgbot.Bot, update *models.Update) {
	if update.CallbackQuery == nil {
		return
	}
	cb := update.CallbackQuery
	if cb.Message.Message == nil {
		h.answerCB(ctx, b, cb.ID, "Сообщение устарело — вызови /start ещё раз.", true)
		return
	}
	query := strings.TrimPrefix(cb.Data, "demo:")
	h.answerCB(ctx, b, cb.ID, "", false)
	h.executeSearch(ctx, b, cb.From.ID, cb.Message.Message.Chat.ID, query)
}

func (h *Handler) handleExpiredCallback(ctx context.Context, b *tgbot.Bot, cb *models.CallbackQuery, canExtractQuery bool) {
	h.answerCB(ctx, b, cb.ID, "Результаты поиска устарели. Нажми «Повторить поиск» или отправь название книги.", true)
	if cb.Message.Message == nil {
		return
	}
	var kb models.ReplyMarkup = &models.InlineKeyboardMarkup{InlineKeyboard: [][]models.InlineKeyboardButton{}}
	if canExtractQuery {
		if q := extractQueryFromMessageText(cb.Message.Message.Text); q != "" {
			kb = expiredKeyboard(q)
		}
	}
	h.editMarkup(ctx, b, &tgbot.EditMessageReplyMarkupParams{
		ChatID:      cb.Message.Message.Chat.ID,
		MessageID:   cb.Message.Message.ID,
		ReplyMarkup: kb,
	})
}

func extractQueryFromMessageText(text string) string {
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		clean, msg := ValidateQuery(line)
		if msg == "" {
			return clean
		}
		return ""
	}
	return ""
}

func (h *Handler) getUserCity(ctx context.Context, userID int64) string {
	city, err := h.store.GetUserCity(ctx, userID)
	if err != nil {
		h.logger.Warn("get user city failed", "user_id", userID, "err", err)
		return domain.CityMinsk
	}
	if city != domain.CityBelarus {
		return domain.CityMinsk
	}
	return city
}

func (h *Handler) getUserLang(ctx context.Context, userID int64) string {
	lang, err := h.store.GetUserLang(ctx, userID)
	if err != nil {
		h.logger.Warn("get user lang failed", "user_id", userID, "err", err)
		return domain.LangAll
	}
	if lang != domain.LangEN {
		return domain.LangAll
	}
	return lang
}

func (h *Handler) sendMsg(ctx context.Context, b *tgbot.Bot, params *tgbot.SendMessageParams) *models.Message {
	msg, err := b.SendMessage(ctx, params)
	if err != nil {
		h.logger.Warn("telegram sendMessage failed", "chat_id", params.ChatID, "err", err)
		return nil
	}
	return msg
}

func isMessageNotModified(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "message is not modified")
}

func (h *Handler) editMsg(ctx context.Context, b *tgbot.Bot, params *tgbot.EditMessageTextParams) bool {
	if _, err := b.EditMessageText(ctx, params); err != nil {
		if isMessageNotModified(err) {
			return true
		}
		h.logger.Warn("telegram editMessageText failed", "chat_id", params.ChatID, "msg_id", params.MessageID, "err", err)
		return false
	}
	return true
}

func (h *Handler) editMarkup(ctx context.Context, b *tgbot.Bot, params *tgbot.EditMessageReplyMarkupParams) {
	if _, err := b.EditMessageReplyMarkup(ctx, params); err != nil && !isMessageNotModified(err) {
		h.logger.Warn("telegram editMessageReplyMarkup failed", "chat_id", params.ChatID, "msg_id", params.MessageID, "err", err)
	}
}

func (h *Handler) deleteMsg(ctx context.Context, b *tgbot.Bot, chatID int64, msgID int) {
	if msgID <= 0 {
		return
	}
	if _, err := b.DeleteMessage(ctx, &tgbot.DeleteMessageParams{ChatID: chatID, MessageID: msgID}); err != nil {
		h.logger.Warn("telegram deleteMessage failed", "chat_id", chatID, "msg_id", msgID, "err", err)
	}
}

func (h *Handler) answerCB(ctx context.Context, b *tgbot.Bot, cbID, text string, showAlert bool) {
	if _, err := b.AnswerCallbackQuery(ctx, &tgbot.AnswerCallbackQueryParams{
		CallbackQueryID: cbID,
		Text:            text,
		ShowAlert:       showAlert,
	}); err != nil {
		h.logger.Warn("telegram answerCallbackQuery failed", "cb_id", cbID, "err", err)
	}
}

func (h *Handler) sendTyping(ctx context.Context, b *tgbot.Bot, chatID int64) {
	h.sendChatAction(ctx, b, chatID, models.ChatActionTyping)
}

func (h *Handler) sendChatAction(ctx context.Context, b *tgbot.Bot, chatID int64, action models.ChatAction) {
	if _, err := b.SendChatAction(ctx, &tgbot.SendChatActionParams{
		ChatID: chatID,
		Action: action,
	}); err != nil {
		h.logger.Warn("telegram sendChatAction failed", "chat_id", chatID, "action", action, "err", err)
	}
}

func welcomeText(city, lang string) string {
	return strings.Join([]string{
		"<b>BookFinder BY</b> — поиск книг в книжных магазинах Минска/Беларуси (включая книги <b>в оригинале на английском</b>) и легальных бесплатных версий.",
		"",
		"<b>Как пользоваться:</b>",
		"1. Напиши название или автора (например, <code>Идиот</code> или <code>Harry Potter</code>).",
		"2. Выбери нужное издание из короткого списка.",
		"3. Получи обложку, описание, точные адреса в Минске и ссылки на открытые библиотеки.",
		"",
		fmt.Sprintf("Текущие настройки: <i>%s · %s</i>", cityLabel(city), langFilterLabel(lang)),
	}, "\n")
}

func searchListKeyboard(sid string, res domain.SearchResult, cityFilter, langFilter, tab, sortBy string) *models.InlineKeyboardMarkup {
	offers, digitals := FilterResultByLang(res, langFilter)
	var rows [][]models.InlineKeyboardButton

	if len(offers) == 0 && len(digitals) == 0 {
		if langFilter == domain.LangEN && (len(res.Offers) > 0 || len(res.Digital) > 0) {
			totalOther := len(res.Offers) + len(res.Digital)
			rows = append(rows, []models.InlineKeyboardButton{{
				Text:         fmt.Sprintf("Показать все языки (%d)", totalOther),
				CallbackData: fmt.Sprintf("list:l:%s:a", sid),
			}})
		} else if langFilter == domain.LangEN {
			rows = append(rows, []models.InlineKeyboardButton{{
				Text:         "Сбросить фильтр (все языки)",
				CallbackData: fmt.Sprintf("list:l:%s:a", sid),
			}})
		}
		if len(res.Offers) == 0 {
			if fbRow := fallbackStoreButtons(res.Query); len(fbRow) > 0 {
				rows = append(rows, fbRow)
			}
		}
		if len(res.FailedSources) > 0 {
			rows = append(rows, []models.InlineKeyboardButton{{
				Text:         "Повторить поиск",
				CallbackData: fmt.Sprintf("retry:%s", sid),
			}})
		}
		if len(rows) == 0 {
			return nil
		}
		return &models.InlineKeyboardMarkup{InlineKeyboard: rows}
	}

	tab = normalizeSearchTab(tab, len(offers), len(digitals))
	sortBy = normalizeSortBy(sortBy)
	if tab == TabDigital {
		limit := min(len(digitals), 6)
		indices := make([]int, 0, limit)
		for i := 0; i < limit; i++ {
			indices = append(indices, digitals[i].Index)
		}
		rows = append(rows, buildCompactNumberRows("pick:d", sid, indices)...)
	} else {
		sortedOffers := SortOffers(offers, sortBy)
		limit := min(len(sortedOffers), 6)
		indices := make([]int, 0, limit)
		for i := 0; i < limit; i++ {
			indices = append(indices, sortedOffers[i].Index)
		}
		rows = append(rows, buildCompactNumberRows("pick:o", sid, indices)...)
	}

	if len(offers) > 0 && len(digitals) > 0 {
		offersLabel := fmt.Sprintf("Магазины (%d)", len(offers))
		digitalLabel := fmt.Sprintf("Бесплатно (%d)", len(digitals))
		if tab == TabDigital {
			digitalLabel = "✓ " + digitalLabel
		} else {
			offersLabel = "✓ " + offersLabel
		}
		rows = append(rows, []models.InlineKeyboardButton{
			{Text: offersLabel, CallbackData: fmt.Sprintf("list:t:%s:%s", sid, TabOffers)},
			{Text: digitalLabel, CallbackData: fmt.Sprintf("list:t:%s:%s", sid, TabDigital)},
		})
	}

	var filterRow []models.InlineKeyboardButton
	if langFilter == domain.LangEN {
		filterRow = append(filterRow, models.InlineKeyboardButton{
			Text:         "Все языки",
			CallbackData: fmt.Sprintf("list:l:%s:a", sid),
		})
	} else {
		filterRow = append(filterRow, models.InlineKeyboardButton{
			Text:         "Только оригинал (EN)",
			CallbackData: fmt.Sprintf("list:l:%s:e", sid),
		})
	}
	if tab == TabOffers {
		if cityFilter == domain.CityMinsk {
			filterRow = append(filterRow, models.InlineKeyboardButton{
				Text:         "Вся Беларусь",
				CallbackData: fmt.Sprintf("list:c:%s:b", sid),
			})
		} else {
			filterRow = append(filterRow, models.InlineKeyboardButton{
				Text:         "Только Минск",
				CallbackData: fmt.Sprintf("list:c:%s:m", sid),
			})
		}
	}
	rows = append(rows, filterRow)

	if tab == TabOffers && len(offers) > 1 {
		if sortBy == SortPrice {
			rows = append(rows, []models.InlineKeyboardButton{{
				Text:         "По релевантности",
				CallbackData: fmt.Sprintf("list:s:%s:%s", sid, SortRelevance),
			}})
		} else {
			rows = append(rows, []models.InlineKeyboardButton{{
				Text:         "Сначала дешёвые",
				CallbackData: fmt.Sprintf("list:s:%s:%s", sid, SortPrice),
			}})
		}
	}

	if len(res.Offers) == 0 {
		if fbRow := fallbackStoreButtons(res.Query); len(fbRow) > 0 {
			rows = append(rows, fbRow)
		}
	}

	if len(res.FailedSources) > 0 {
		rows = append(rows, []models.InlineKeyboardButton{{
			Text:         "Повторить поиск",
			CallbackData: fmt.Sprintf("retry:%s", sid),
		}})
	}

	return &models.InlineKeyboardMarkup{InlineKeyboard: rows}
}

func fallbackStoreButtons(query string) []models.InlineKeyboardButton {
	trimmed := strings.TrimSpace(query)
	if trimmed == "" {
		return nil
	}
	q := url.QueryEscape(trimmed)
	return []models.InlineKeyboardButton{
		{Text: "OZ.by ↗", URL: "https://oz.by/search/?q=" + q},
		{Text: "Wildberries ↗", URL: "https://www.wildberries.by/catalog/0/search.aspx?search=" + q},
		{Text: "Литрес ↗", URL: "https://www.litres.ru/search/?q=" + q},
	}
}

func buildCompactNumberRows(prefix, sid string, indices []int) [][]models.InlineKeyboardButton {
	var rows [][]models.InlineKeyboardButton
	var row []models.InlineKeyboardButton
	for i, origIdx := range indices {
		row = append(row, models.InlineKeyboardButton{
			Text:         strconv.Itoa(i + 1),
			CallbackData: fmt.Sprintf("%s:%s:%d", prefix, sid, origIdx),
		})
		if len(row) == 3 {
			rows = append(rows, row)
			row = nil
		}
	}
	if len(row) > 0 {
		rows = append(rows, row)
	}
	return rows
}

func isSafeHTTPURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return false
	}
	return u.Scheme == "https" || u.Scheme == "http"
}

func offerDetailKeyboard(sid string, offer domain.BookOffer, offerIdx int, cityFilter string, includeHeader, showBack bool, photoMsgID int) *models.InlineKeyboardMarkup {
	hdrFlag := "0"
	if includeHeader {
		hdrFlag = "1"
	}
	backFlag := "0"
	if showBack {
		backFlag = "1"
	}

	var rows [][]models.InlineKeyboardButton
	if isSafeHTTPURL(offer.URL) {
		openLabel := "Открыть в " + SourceLabel(offer.Source)
		if offer.PriceBYN != "" {
			openLabel += " · " + offer.PriceBYN + " BYN"
		}
		openLabel += " ↗"
		rows = append(rows, []models.InlineKeyboardButton{{
			Text: openLabel,
			URL:  offer.URL,
		}})
	}

	var cityBtn models.InlineKeyboardButton
	if cityFilter == domain.CityMinsk {
		cityBtn = models.InlineKeyboardButton{
			Text:         "Вся Беларусь",
			CallbackData: fmt.Sprintf("pick:c:%s:b:%d:%s:%s:%d", sid, offerIdx, hdrFlag, backFlag, photoMsgID),
		}
	} else {
		cityBtn = models.InlineKeyboardButton{
			Text:         "Только Минск",
			CallbackData: fmt.Sprintf("pick:c:%s:m:%d:%s:%s:%d", sid, offerIdx, hdrFlag, backFlag, photoMsgID),
		}
	}
	favBtn := models.InlineKeyboardButton{
		Text:         "В избранное",
		CallbackData: fmt.Sprintf("fav:o:%s:%d", sid, offerIdx),
	}
	rows = append(rows, []models.InlineKeyboardButton{cityBtn, favBtn})

	if showBack {
		rows = append(rows, []models.InlineKeyboardButton{{
			Text:         "← К списку",
			CallbackData: fmt.Sprintf("list:b:%s:%d:%s", sid, photoMsgID, TabOffers),
		}})
	}

	return &models.InlineKeyboardMarkup{InlineKeyboard: rows}
}

func digitalDetailKeyboard(sid string, d domain.DigitalBook, digIdx int) *models.InlineKeyboardMarkup {
	var rows [][]models.InlineKeyboardButton

	if isSafeHTTPURL(d.EPUBURL) {
		rows = append(rows, []models.InlineKeyboardButton{
			{Text: "Получить EPUB в чат", CallbackData: fmt.Sprintf("dl:e:%s:%d", sid, digIdx)},
			{Text: "Открыть ссылку ↗", URL: d.EPUBURL},
		})
	}

	var extraRow []models.InlineKeyboardButton
	if isSafeHTTPURL(d.PDFURL) {
		extraRow = append(extraRow, models.InlineKeyboardButton{Text: "Скачать PDF ↗", URL: d.PDFURL})
	}
	if isSafeHTTPURL(d.ReaderURL) {
		extraRow = append(extraRow, models.InlineKeyboardButton{Text: "Читать онлайн ↗", URL: d.ReaderURL})
	}
	if len(extraRow) > 0 {
		rows = append(rows, extraRow)
	}

	rows = append(rows, []models.InlineKeyboardButton{
		{Text: "← К списку", CallbackData: fmt.Sprintf("list:b:%s:0:%s", sid, TabDigital)},
		{Text: "В избранное", CallbackData: fmt.Sprintf("fav:d:%s:%d", sid, digIdx)},
	})

	return &models.InlineKeyboardMarkup{InlineKeyboard: rows}
}

func startKeyboard(city, lang string) *models.InlineKeyboardMarkup {
	var langBtn, cityBtn models.InlineKeyboardButton
	if lang == domain.LangEN {
		langBtn = models.InlineKeyboardButton{Text: "Язык: только EN (переключить)", CallbackData: "set:l:s:a"}
	} else {
		langBtn = models.InlineKeyboardButton{Text: "Язык: все (вкл. EN)", CallbackData: "set:l:s:e"}
	}
	if city == domain.CityBelarus {
		cityBtn = models.InlineKeyboardButton{Text: "Регион: вся Беларусь", CallbackData: "set:c:s:m"}
	} else {
		cityBtn = models.InlineKeyboardButton{Text: "Регион: Минск", CallbackData: "set:c:s:b"}
	}
	return &models.InlineKeyboardMarkup{
		InlineKeyboard: [][]models.InlineKeyboardButton{
			{
				{Text: "Достоевский Идиот", CallbackData: "demo:Достоевский Идиот"},
				{Text: "Harry Potter", CallbackData: "demo:Harry Potter"},
			},
			{langBtn},
			{cityBtn},
		},
	}
}

func cityKeyboard(activeCity string) *models.InlineKeyboardMarkup {
	minskLabel := "Минск"
	byLabel := "Вся Беларусь"
	if activeCity == domain.CityBelarus {
		byLabel = "✓ " + byLabel
	} else {
		minskLabel = "✓ " + minskLabel
	}
	return &models.InlineKeyboardMarkup{
		InlineKeyboard: [][]models.InlineKeyboardButton{{
			{Text: minskLabel, CallbackData: "set:c:c:m"},
			{Text: byLabel, CallbackData: "set:c:c:b"},
		}},
	}
}

func langKeyboard(activeLang string) *models.InlineKeyboardMarkup {
	allLabel := "Все языки"
	enLabel := "Только оригинал (EN)"
	if activeLang == domain.LangEN {
		enLabel = "✓ " + enLabel
	} else {
		allLabel = "✓ " + allLabel
	}
	return &models.InlineKeyboardMarkup{
		InlineKeyboard: [][]models.InlineKeyboardButton{{
			{Text: allLabel, CallbackData: "set:l:l:a"},
			{Text: enLabel, CallbackData: "set:l:l:e"},
		}},
	}
}

func favoritesKeyboard(shown []domain.FavoriteBook) *models.InlineKeyboardMarkup {
	if len(shown) == 0 {
		return nil
	}
	var rows [][]models.InlineKeyboardButton
	var row []models.InlineKeyboardButton
	for i, f := range shown {
		row = append(row, models.InlineKeyboardButton{
			Text:         fmt.Sprintf("Удалить #%d", i+1),
			CallbackData: fmt.Sprintf("fav:del:%d", f.ID),
		})
		if len(row) == 3 {
			rows = append(rows, row)
			row = nil
		}
	}
	if len(row) > 0 {
		rows = append(rows, row)
	}
	return &models.InlineKeyboardMarkup{InlineKeyboard: rows}
}

func expiredKeyboard(query string) *models.InlineKeyboardMarkup {
	return &models.InlineKeyboardMarkup{
		InlineKeyboard: [][]models.InlineKeyboardButton{{
			{
				Text:         fmt.Sprintf("Повторить поиск «%s»", truncateUTF16(query, 24)),
				CallbackData: buildRetryQueryCallback(query),
			},
		}},
	}
}

func buildRetryQueryCallback(query string) string {
	const prefix = "retryq:"
	var b strings.Builder
	b.WriteString(prefix)
	for _, r := range query {
		rLen := utf8.RuneLen(r)
		if rLen < 0 {
			continue
		}
		if b.Len()+rLen > maxCallbackDataBytes {
			break
		}
		b.WriteRune(r)
	}
	return b.String()
}

func optionalMarkup(kb *models.InlineKeyboardMarkup) models.ReplyMarkup {
	if kb == nil || len(kb.InlineKeyboard) == 0 {
		return nil
	}
	return kb
}

func parseSIDIndex(rest string) (string, int, bool) {
	parts := strings.Split(rest, ":")
	if len(parts) != 2 || parts[0] == "" {
		return "", 0, false
	}
	idx, err := strconv.Atoi(parts[1])
	if err != nil {
		return "", 0, false
	}
	return parts[0], idx, true
}

func decodeCityCode(raw string) string {
	if raw == "b" || raw == domain.CityBelarus {
		return domain.CityBelarus
	}
	return domain.CityMinsk
}

func decodeLangCode(raw string) string {
	if raw == "e" || raw == domain.LangEN {
		return domain.LangEN
	}
	return domain.LangAll
}
