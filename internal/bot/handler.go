package bot

import (
	"context"
	"fmt"
	"html"
	"log/slog"
	"strings"
	"sync"
	"time"

	tgbot "github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/IvanNas-cmd/bookfinder-by/internal/domain"
)

const (
	maxCachedUserResults = 1000
	userResultTTL        = time.Hour
)

// BookFinder is the search service interface consumed by the Telegram handler.
type BookFinder interface {
	Search(ctx context.Context, query string) (domain.SearchResult, error)
}

// UserStore persists user city preferences and favorite books.
type UserStore interface {
	GetUserCity(ctx context.Context, userID int64) (string, error)
	SetUserCity(ctx context.Context, userID int64, city string) error
	AddFavorite(ctx context.Context, userID int64, title, url string) error
	ListFavorites(ctx context.Context, userID int64, limit int) ([]domain.FavoriteBook, error)
}

type cachedUserResult struct {
	res     domain.SearchResult
	savedAt time.Time
}

// Handler wires Telegram updates to the BookFinder service and UserStore.
type Handler struct {
	finder  BookFinder
	store   UserStore
	limiter *RateLimiter
	logger  *slog.Logger

	mu          sync.RWMutex
	lastResults map[int64]cachedUserResult
}

// NewHandler creates a Telegram bot handler.
func NewHandler(finder BookFinder, store UserStore, logger *slog.Logger) *Handler {
	if logger == nil {
		logger = slog.Default()
	}
	return &Handler{
		finder:      finder,
		store:       store,
		limiter:     NewRateLimiter(2 * time.Second),
		logger:      logger,
		lastResults: make(map[int64]cachedUserResult),
	}
}

// Register attaches all command, text, and callback handlers to the Telegram bot instance.
func (h *Handler) Register(b *tgbot.Bot) {
	b.RegisterHandler(tgbot.HandlerTypeMessageText, "/start", tgbot.MatchTypePrefix, h.handleStart)
	b.RegisterHandler(tgbot.HandlerTypeMessageText, "/help", tgbot.MatchTypePrefix, h.handleStart)
	b.RegisterHandler(tgbot.HandlerTypeMessageText, "/city", tgbot.MatchTypePrefix, h.handleCity)
	b.RegisterHandler(tgbot.HandlerTypeMessageText, "/favorites", tgbot.MatchTypePrefix, h.handleFavorites)
	b.RegisterHandler(tgbot.HandlerTypeCallbackQueryData, "city:", tgbot.MatchTypePrefix, h.handleCityCallback)
	b.RegisterHandler(tgbot.HandlerTypeCallbackQueryData, "fav:add", tgbot.MatchTypeExact, h.handleFavoriteCallback)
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

	userID := update.Message.From.ID
	chatID := update.Message.Chat.ID

	query, validationMsg := ValidateQuery(raw)
	if validationMsg != "" {
		_, _ = b.SendMessage(ctx, &tgbot.SendMessageParams{
			ChatID: chatID,
			Text:   validationMsg,
		})
		return
	}

	if !h.limiter.Allow(userID) {
		_, _ = b.SendMessage(ctx, &tgbot.SendMessageParams{
			ChatID: chatID,
			Text:   "Подожди пару секунд перед следующим запросом.",
		})
		return
	}

	_, _ = b.SendChatAction(ctx, &tgbot.SendChatActionParams{
		ChatID: chatID,
		Action: models.ChatActionTyping,
	})

	city, err := h.store.GetUserCity(ctx, userID)
	if err != nil {
		city = domain.CityMinsk
	}

	res, err := h.finder.Search(ctx, query)
	if err != nil {
		h.logger.Error("search failed", "user_id", userID, "query", query, "err", err)
		_, _ = b.SendMessage(ctx, &tgbot.SendMessageParams{
			ChatID: chatID,
			Text:   "Не удалось выполнить поиск. Попробуй повторить чуть позже.",
		})
		return
	}

	h.saveLastResult(userID, res)

	if coverURL, caption := FormatBookPreview(res); coverURL != "" {
		_, photoErr := b.SendPhoto(ctx, &tgbot.SendPhotoParams{
			ChatID:    chatID,
			Photo:     &models.InputFileString{Data: coverURL},
			Caption:   caption,
			ParseMode: models.ParseModeHTML,
		})
		if photoErr != nil {
			h.logger.Warn("send cover photo failed, continuing with text", "url", coverURL, "err", photoErr)
			if caption != "" {
				_, _ = b.SendMessage(ctx, &tgbot.SendMessageParams{
					ChatID:    chatID,
					Text:      caption,
					ParseMode: models.ParseModeHTML,
				})
			}
		}
	} else if caption != "" {
		_, _ = b.SendMessage(ctx, &tgbot.SendMessageParams{
			ChatID:    chatID,
			Text:      caption,
			ParseMode: models.ParseModeHTML,
		})
	}

	msg := FormatSearchResult(res, city)
	_, err = b.SendMessage(ctx, &tgbot.SendMessageParams{
		ChatID:             chatID,
		Text:               msg,
		ParseMode:          models.ParseModeHTML,
		ReplyMarkup:        resultKeyboard(city, len(res.Offers) > 0 || len(res.Digital) > 0),
		LinkPreviewOptions: &models.LinkPreviewOptions{IsDisabled: tgbot.True()},
	})
	if err != nil {
		h.logger.Error("send search result failed", "err", err)
	}
}

func (h *Handler) handleInlineQuery(ctx context.Context, b *tgbot.Bot, iq *models.InlineQuery) {
	query, validationMsg := ValidateQuery(iq.Query)
	if validationMsg != "" {
		return
	}
	res, err := h.finder.Search(ctx, query)
	if err != nil {
		h.logger.Warn("inline search failed", "query", query, "err", err)
		return
	}

	coverURL, _ := FormatBookPreview(res)
	desc := "Найти в магазинах Минска/РБ и открытых библиотеках"
	if len(res.Offers) > 0 && res.Offers[0].PriceBYN != "" {
		desc = fmt.Sprintf("от %s BYN · %d предл. · %d эл. версий", res.Offers[0].PriceBYN, len(res.Offers), len(res.Digital))
	}

	article := &models.InlineQueryResultArticle{
		ID:           "book-1",
		Title:        truncate(res.Query, 64),
		Description:  desc,
		ThumbnailURL: coverURL,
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

func (h *Handler) saveLastResult(userID int64, res domain.SearchResult) {
	now := time.Now()
	h.mu.Lock()
	defer h.mu.Unlock()

	if len(h.lastResults) >= maxCachedUserResults {
		for k, v := range h.lastResults {
			if now.Sub(v.savedAt) > userResultTTL {
				delete(h.lastResults, k)
			}
		}
		// If still at capacity after pruning expired entries, clear to bound memory strictly.
		if len(h.lastResults) >= maxCachedUserResults {
			clear(h.lastResults)
		}
	}
	h.lastResults[userID] = cachedUserResult{res: res, savedAt: now}
}

func (h *Handler) getLastResult(userID int64) (domain.SearchResult, bool) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	entry, ok := h.lastResults[userID]
	if !ok || time.Since(entry.savedAt) > userResultTTL {
		return domain.SearchResult{}, false
	}
	return entry.res, true
}

func (h *Handler) handleStart(ctx context.Context, b *tgbot.Bot, update *models.Update) {
	if update.Message == nil {
		return
	}
	welcome := strings.Join([]string{
		"<b>BookFinder BY</b> — поиск книг в магазинах Минска/Беларуси и легальных PDF/EPUB.",
		"",
		"Просто напиши название книги или автора (например: <code>Мастер и Маргарита</code> или <code>Think Python</code>).",
		"",
		"<b>Команды:</b>",
		"/city — переключить регион (Минск / Вся Беларусь)",
		"/favorites — сохранённые книги",
	}, "\n")

	_, _ = b.SendMessage(ctx, &tgbot.SendMessageParams{
		ChatID:    update.Message.Chat.ID,
		Text:      welcome,
		ParseMode: models.ParseModeHTML,
	})
}

func (h *Handler) handleCity(ctx context.Context, b *tgbot.Bot, update *models.Update) {
	if update.Message == nil || update.Message.From == nil {
		return
	}
	city, _ := h.store.GetUserCity(ctx, update.Message.From.ID)
	label := "Минск"
	if city == domain.CityBelarus {
		label = "Вся Беларусь"
	}
	_, _ = b.SendMessage(ctx, &tgbot.SendMessageParams{
		ChatID:      update.Message.Chat.ID,
		Text:        fmt.Sprintf("Текущий регион поиска магазинов: <b>%s</b>.\nВыбери нужный:", label),
		ParseMode:   models.ParseModeHTML,
		ReplyMarkup: cityKeyboard(),
	})
}

func (h *Handler) handleFavorites(ctx context.Context, b *tgbot.Bot, update *models.Update) {
	if update.Message == nil || update.Message.From == nil {
		return
	}
	favs, err := h.store.ListFavorites(ctx, update.Message.From.ID, 20)
	if err != nil {
		h.logger.Error("list favorites failed", "err", err)
		return
	}
	if len(favs) == 0 {
		_, _ = b.SendMessage(ctx, &tgbot.SendMessageParams{
			ChatID: update.Message.Chat.ID,
			Text:   "В избранном пока пусто. Нажми «В избранное» под любой найденной книгой.",
		})
		return
	}
	var sb strings.Builder
	sb.WriteString("<b>Избранные книги:</b>\n\n")
	for i, f := range favs {
		fmt.Fprintf(&sb, "%d. <a href=\"%s\">%s</a>\n", i+1, html.EscapeString(f.URL), html.EscapeString(f.Title))
	}
	_, _ = b.SendMessage(ctx, &tgbot.SendMessageParams{
		ChatID:             update.Message.Chat.ID,
		Text:               sb.String(),
		ParseMode:          models.ParseModeHTML,
		LinkPreviewOptions: &models.LinkPreviewOptions{IsDisabled: tgbot.True()},
	})
}

func (h *Handler) handleCityCallback(ctx context.Context, b *tgbot.Bot, update *models.Update) {
	if update.CallbackQuery == nil {
		return
	}
	cb := update.CallbackQuery
	targetCity := strings.TrimPrefix(cb.Data, "city:")
	if targetCity != domain.CityMinsk && targetCity != domain.CityBelarus {
		targetCity = domain.CityMinsk
	}
	_ = h.store.SetUserCity(ctx, cb.From.ID, targetCity)

	_, _ = b.AnswerCallbackQuery(ctx, &tgbot.AnswerCallbackQueryParams{
		CallbackQueryID: cb.ID,
		Text:            "Регион обновлён",
	})

	last, hasLast := h.getLastResult(cb.From.ID)
	if hasLast && cb.Message.Message != nil {
		_, _ = b.EditMessageText(ctx, &tgbot.EditMessageTextParams{
			ChatID:             cb.Message.Message.Chat.ID,
			MessageID:          cb.Message.Message.ID,
			Text:               FormatSearchResult(last, targetCity),
			ParseMode:          models.ParseModeHTML,
			ReplyMarkup:        resultKeyboard(targetCity, len(last.Offers) > 0 || len(last.Digital) > 0),
			LinkPreviewOptions: &models.LinkPreviewOptions{IsDisabled: tgbot.True()},
		})
	}
}

func (h *Handler) handleFavoriteCallback(ctx context.Context, b *tgbot.Bot, update *models.Update) {
	if update.CallbackQuery == nil {
		return
	}
	cb := update.CallbackQuery
	last, ok := h.getLastResult(cb.From.ID)
	if !ok {
		_, _ = b.AnswerCallbackQuery(ctx, &tgbot.AnswerCallbackQueryParams{
			CallbackQueryID: cb.ID,
			Text:            "Сначала выполни поиск книги.",
		})
		return
	}

	var title, link string
	switch {
	case len(last.Offers) > 0:
		title, link = last.Offers[0].Title, last.Offers[0].URL
	case len(last.Digital) > 0:
		title = last.Digital[0].Title
		link = last.Digital[0].PDFURL
		if link == "" {
			link = last.Digital[0].ReaderURL
		}
	}
	if link == "" {
		_, _ = b.AnswerCallbackQuery(ctx, &tgbot.AnswerCallbackQueryParams{
			CallbackQueryID: cb.ID,
			Text:            "Нечего сохранять.",
		})
		return
	}

	if err := h.store.AddFavorite(ctx, cb.From.ID, title, link); err != nil {
		h.logger.Error("add favorite failed", "err", err)
	}
	_, _ = b.AnswerCallbackQuery(ctx, &tgbot.AnswerCallbackQueryParams{
		CallbackQueryID: cb.ID,
		Text:            "Сохранено в /favorites",
	})
}

func resultKeyboard(currentCity string, hasResult bool) *models.InlineKeyboardMarkup {
	var row []models.InlineKeyboardButton
	if currentCity == domain.CityMinsk {
		row = append(row, models.InlineKeyboardButton{Text: "Показать всю Беларусь", CallbackData: "city:" + domain.CityBelarus})
	} else {
		row = append(row, models.InlineKeyboardButton{Text: "Только Минск", CallbackData: "city:" + domain.CityMinsk})
	}
	if hasResult {
		row = append(row, models.InlineKeyboardButton{Text: "В избранное", CallbackData: "fav:add"})
	}
	return &models.InlineKeyboardMarkup{InlineKeyboard: [][]models.InlineKeyboardButton{row}}
}

func cityKeyboard() *models.InlineKeyboardMarkup {
	return &models.InlineKeyboardMarkup{
		InlineKeyboard: [][]models.InlineKeyboardButton{{
			{Text: "Минск", CallbackData: "city:" + domain.CityMinsk},
			{Text: "Вся Беларусь", CallbackData: "city:" + domain.CityBelarus},
		}},
	}
}
