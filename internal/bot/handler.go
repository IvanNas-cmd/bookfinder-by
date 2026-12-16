package bot

import (
	"context"
	"fmt"
	"html"
	"log/slog"
	"strconv"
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

// UserStore persists user city preferences, language filter, and favorite books.
type UserStore interface {
	GetUserCity(ctx context.Context, userID int64) (string, error)
	SetUserCity(ctx context.Context, userID int64, city string) error
	GetUserLang(ctx context.Context, userID int64) (string, error)
	SetUserLang(ctx context.Context, userID int64, lang string) error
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
	b.RegisterHandler(tgbot.HandlerTypeMessageText, "/lang", tgbot.MatchTypePrefix, h.handleLang)
	b.RegisterHandler(tgbot.HandlerTypeMessageText, "/favorites", tgbot.MatchTypePrefix, h.handleFavorites)
	b.RegisterHandler(tgbot.HandlerTypeCallbackQueryData, "city:", tgbot.MatchTypePrefix, h.handleCityCallback)
	b.RegisterHandler(tgbot.HandlerTypeCallbackQueryData, "lang:", tgbot.MatchTypePrefix, h.handleLangCallback)
	b.RegisterHandler(tgbot.HandlerTypeCallbackQueryData, "pick:", tgbot.MatchTypePrefix, h.handlePickCallback)
	b.RegisterHandler(tgbot.HandlerTypeCallbackQueryData, "list:back", tgbot.MatchTypeExact, h.handleBackToListCallback)
	b.RegisterHandler(tgbot.HandlerTypeCallbackQueryData, "fav:", tgbot.MatchTypePrefix, h.handleFavoriteCallback)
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
	lang, err := h.store.GetUserLang(ctx, userID)
	if err != nil {
		lang = domain.LangAll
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

	offers, digitals := FilterResultByLang(res, lang)
	// Fast path: if exactly 1 offer matched and no separate digital choices, open its detail card immediately.
	if len(offers) == 1 && len(digitals) == 0 {
		h.sendOfferDetail(ctx, b, chatID, offers[0].Index, res, city)
		return
	}

	msg := FormatSearchList(res, city, lang)
	_, err = b.SendMessage(ctx, &tgbot.SendMessageParams{
		ChatID:             chatID,
		Text:               msg,
		ParseMode:          models.ParseModeHTML,
		ReplyMarkup:        searchListKeyboard(res, city, lang),
		LinkPreviewOptions: &models.LinkPreviewOptions{IsDisabled: tgbot.True()},
	})
	if err != nil {
		h.logger.Error("send search list failed", "err", err)
	}
}

func (h *Handler) sendOfferDetail(ctx context.Context, b *tgbot.Bot, chatID int64, offerIdx int, res domain.SearchResult, city string) {
	if offerIdx < 0 || offerIdx >= len(res.Offers) {
		return
	}
	offer := res.Offers[offerIdx]
	kb := offerDetailKeyboard(offerIdx, city)

	if offer.CoverURL != "" {
		caption := FormatOfferCaption(offer)
		_, photoErr := b.SendPhoto(ctx, &tgbot.SendPhotoParams{
			ChatID:    chatID,
			Photo:     &models.InputFileString{Data: offer.CoverURL},
			Caption:   caption,
			ParseMode: models.ParseModeHTML,
		})
		if photoErr != nil {
			h.logger.Warn("send cover photo failed, sending single text card", "url", offer.CoverURL, "err", photoErr)
			_, _ = b.SendMessage(ctx, &tgbot.SendMessageParams{
				ChatID:             chatID,
				Text:               FormatOfferDetail(offer, city, res.Digital, true),
				ParseMode:          models.ParseModeHTML,
				ReplyMarkup:        kb,
				LinkPreviewOptions: &models.LinkPreviewOptions{IsDisabled: tgbot.True()},
			})
			return
		}
		// Send clean store availability + links message right under the cover.
		_, _ = b.SendMessage(ctx, &tgbot.SendMessageParams{
			ChatID:             chatID,
			Text:               FormatOfferDetail(offer, city, res.Digital, false),
			ParseMode:          models.ParseModeHTML,
			ReplyMarkup:        kb,
			LinkPreviewOptions: &models.LinkPreviewOptions{IsDisabled: tgbot.True()},
		})
		return
	}

	_, _ = b.SendMessage(ctx, &tgbot.SendMessageParams{
		ChatID:             chatID,
		Text:               FormatOfferDetail(offer, city, res.Digital, true),
		ParseMode:          models.ParseModeHTML,
		ReplyMarkup:        kb,
		LinkPreviewOptions: &models.LinkPreviewOptions{IsDisabled: tgbot.True()},
	})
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
		Title:        truncate(res.Query, 64),
		Description:  desc,
		ThumbnailURL: thumb,
		InputMessageContent: &models.InputTextMessageContent{
			MessageText:        FormatSearchList(res, domain.CityMinsk, domain.LangAll),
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
	if update.Message == nil || update.Message.From == nil {
		return
	}
	city, _ := h.store.GetUserCity(ctx, update.Message.From.ID)
	lang, _ := h.store.GetUserLang(ctx, update.Message.From.ID)

	welcome := strings.Join([]string{
		"<b>BookFinder BY</b> — поиск книг в книжных магазинах Минска/Беларуси (включая книги <b>в оригинале на английском</b>) и легальных бесплатных версий.",
		"",
		"<b>Как пользоваться:</b>",
		"1. Напиши название или автора (например, <code>Идиот</code> или <code>Harry Potter</code>).",
		"2. Выбери нужное издание из короткого списка.",
		"3. Получи обложку, описание, точные адреса в Минске и ссылки на открытые библиотеки.",
		"",
		fmt.Sprintf("Текущие настройки: <i>%s · %s</i>", cityLabel(city), langFilterLabel(lang)),
	}, "\n")

	_, _ = b.SendMessage(ctx, &tgbot.SendMessageParams{
		ChatID:      update.Message.Chat.ID,
		Text:        welcome,
		ParseMode:   models.ParseModeHTML,
		ReplyMarkup: startKeyboard(city, lang),
	})
}

func (h *Handler) handleCity(ctx context.Context, b *tgbot.Bot, update *models.Update) {
	if update.Message == nil || update.Message.From == nil {
		return
	}
	city, _ := h.store.GetUserCity(ctx, update.Message.From.ID)
	_, _ = b.SendMessage(ctx, &tgbot.SendMessageParams{
		ChatID:      update.Message.Chat.ID,
		Text:        fmt.Sprintf("Текущий регион поиска магазинов: <b>%s</b>.\nВыбери нужный:", cityLabel(city)),
		ParseMode:   models.ParseModeHTML,
		ReplyMarkup: cityKeyboard(),
	})
}

func (h *Handler) handleLang(ctx context.Context, b *tgbot.Bot, update *models.Update) {
	if update.Message == nil || update.Message.From == nil {
		return
	}
	lang, _ := h.store.GetUserLang(ctx, update.Message.From.ID)
	_, _ = b.SendMessage(ctx, &tgbot.SendMessageParams{
		ChatID:      update.Message.Chat.ID,
		Text:        fmt.Sprintf("Текущий фильтр языка: <b>%s</b>.\nВыбери режим:", langFilterLabel(lang)),
		ParseMode:   models.ParseModeHTML,
		ReplyMarkup: langKeyboard(),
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
			Text:   "В избранном пока пусто. Открой любую книгу и нажми «В избранное».",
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
	lang, _ := h.store.GetUserLang(ctx, cb.From.ID)
	if cb.Message.Message != nil {
		if hasLast {
			_, _ = b.EditMessageText(ctx, &tgbot.EditMessageTextParams{
				ChatID:             cb.Message.Message.Chat.ID,
				MessageID:          cb.Message.Message.ID,
				Text:               FormatSearchList(last, targetCity, lang),
				ParseMode:          models.ParseModeHTML,
				ReplyMarkup:        searchListKeyboard(last, targetCity, lang),
				LinkPreviewOptions: &models.LinkPreviewOptions{IsDisabled: tgbot.True()},
			})
		} else {
			_, _ = b.EditMessageText(ctx, &tgbot.EditMessageTextParams{
				ChatID:      cb.Message.Message.Chat.ID,
				MessageID:   cb.Message.Message.ID,
				Text:        fmt.Sprintf("Текущий регион поиска: <b>%s</b>.\nНапиши название книги или автора.", cityLabel(targetCity)),
				ParseMode:   models.ParseModeHTML,
				ReplyMarkup: cityKeyboard(),
			})
		}
	}
}

func (h *Handler) handleLangCallback(ctx context.Context, b *tgbot.Bot, update *models.Update) {
	if update.CallbackQuery == nil {
		return
	}
	cb := update.CallbackQuery
	targetLang := strings.TrimPrefix(cb.Data, "lang:")
	if targetLang != domain.LangEN {
		targetLang = domain.LangAll
	}
	_ = h.store.SetUserLang(ctx, cb.From.ID, targetLang)

	_, _ = b.AnswerCallbackQuery(ctx, &tgbot.AnswerCallbackQueryParams{
		CallbackQueryID: cb.ID,
		Text:            "Фильтр языка обновлён",
	})

	last, hasLast := h.getLastResult(cb.From.ID)
	city, _ := h.store.GetUserCity(ctx, cb.From.ID)
	if cb.Message.Message != nil {
		if hasLast {
			_, _ = b.EditMessageText(ctx, &tgbot.EditMessageTextParams{
				ChatID:             cb.Message.Message.Chat.ID,
				MessageID:          cb.Message.Message.ID,
				Text:               FormatSearchList(last, city, targetLang),
				ParseMode:          models.ParseModeHTML,
				ReplyMarkup:        searchListKeyboard(last, city, targetLang),
				LinkPreviewOptions: &models.LinkPreviewOptions{IsDisabled: tgbot.True()},
			})
		} else {
			_, _ = b.EditMessageText(ctx, &tgbot.EditMessageTextParams{
				ChatID:      cb.Message.Message.Chat.ID,
				MessageID:   cb.Message.Message.ID,
				Text:        fmt.Sprintf("Фильтр языка: <b>%s</b>.\nНапиши название книги или автора.", langFilterLabel(targetLang)),
				ParseMode:   models.ParseModeHTML,
				ReplyMarkup: langKeyboard(),
			})
		}
	}
}

func (h *Handler) handlePickCallback(ctx context.Context, b *tgbot.Bot, update *models.Update) {
	if update.CallbackQuery == nil || update.CallbackQuery.Message.Message == nil {
		return
	}
	cb := update.CallbackQuery
	last, ok := h.getLastResult(cb.From.ID)
	if !ok {
		_, _ = b.AnswerCallbackQuery(ctx, &tgbot.AnswerCallbackQueryParams{
			CallbackQueryID: cb.ID,
			Text:            "Результаты устарели — введи название книги ещё раз.",
		})
		return
	}
	_, _ = b.AnswerCallbackQuery(ctx, &tgbot.AnswerCallbackQueryParams{CallbackQueryID: cb.ID})

	city, _ := h.store.GetUserCity(ctx, cb.From.ID)
	chatID := cb.Message.Message.Chat.ID

	switch {
	case strings.HasPrefix(cb.Data, "pick:o:"):
		idx, err := strconv.Atoi(strings.TrimPrefix(cb.Data, "pick:o:"))
		if err != nil || idx < 0 || idx >= len(last.Offers) {
			return
		}
		h.sendOfferDetail(ctx, b, chatID, idx, last, city)
	case strings.HasPrefix(cb.Data, "pick:d:"):
		idx, err := strconv.Atoi(strings.TrimPrefix(cb.Data, "pick:d:"))
		if err != nil || idx < 0 || idx >= len(last.Digital) {
			return
		}
		_, _ = b.EditMessageText(ctx, &tgbot.EditMessageTextParams{
			ChatID:             chatID,
			MessageID:          cb.Message.Message.ID,
			Text:               FormatDigitalDetail(last.Digital[idx]),
			ParseMode:          models.ParseModeHTML,
			ReplyMarkup:        digitalDetailKeyboard(idx),
			LinkPreviewOptions: &models.LinkPreviewOptions{IsDisabled: tgbot.True()},
		})
	case strings.HasPrefix(cb.Data, "pick:city:"):
		// Switch city directly on an open offer detail card: pick:city:<belarus|minsk>:<offerIdx>
		parts := strings.Split(strings.TrimPrefix(cb.Data, "pick:city:"), ":")
		if len(parts) != 2 {
			return
		}
		targetCity := parts[0]
		if targetCity != domain.CityBelarus {
			targetCity = domain.CityMinsk
		}
		idx, err := strconv.Atoi(parts[1])
		if err != nil || idx < 0 || idx >= len(last.Offers) {
			return
		}
		_ = h.store.SetUserCity(ctx, cb.From.ID, targetCity)
		_, _ = b.EditMessageText(ctx, &tgbot.EditMessageTextParams{
			ChatID:             chatID,
			MessageID:          cb.Message.Message.ID,
			Text:               FormatOfferDetail(last.Offers[idx], targetCity, last.Digital, last.Offers[idx].CoverURL == ""),
			ParseMode:          models.ParseModeHTML,
			ReplyMarkup:        offerDetailKeyboard(idx, targetCity),
			LinkPreviewOptions: &models.LinkPreviewOptions{IsDisabled: tgbot.True()},
		})
	}
}

func (h *Handler) handleBackToListCallback(ctx context.Context, b *tgbot.Bot, update *models.Update) {
	if update.CallbackQuery == nil || update.CallbackQuery.Message.Message == nil {
		return
	}
	cb := update.CallbackQuery
	last, ok := h.getLastResult(cb.From.ID)
	if !ok {
		_, _ = b.AnswerCallbackQuery(ctx, &tgbot.AnswerCallbackQueryParams{
			CallbackQueryID: cb.ID,
			Text:            "Введи новый запрос для поиска.",
		})
		return
	}
	_, _ = b.AnswerCallbackQuery(ctx, &tgbot.AnswerCallbackQueryParams{CallbackQueryID: cb.ID})

	city, _ := h.store.GetUserCity(ctx, cb.From.ID)
	lang, _ := h.store.GetUserLang(ctx, cb.From.ID)

	_, _ = b.EditMessageText(ctx, &tgbot.EditMessageTextParams{
		ChatID:             cb.Message.Message.Chat.ID,
		MessageID:          cb.Message.Message.ID,
		Text:               FormatSearchList(last, city, lang),
		ParseMode:          models.ParseModeHTML,
		ReplyMarkup:        searchListKeyboard(last, city, lang),
		LinkPreviewOptions: &models.LinkPreviewOptions{IsDisabled: tgbot.True()},
	})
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
	case strings.HasPrefix(cb.Data, "fav:o:"):
		if idx, err := strconv.Atoi(strings.TrimPrefix(cb.Data, "fav:o:")); err == nil && idx >= 0 && idx < len(last.Offers) {
			title, link = last.Offers[idx].Title, last.Offers[idx].URL
		}
	case strings.HasPrefix(cb.Data, "fav:d:"):
		if idx, err := strconv.Atoi(strings.TrimPrefix(cb.Data, "fav:d:")); err == nil && idx >= 0 && idx < len(last.Digital) {
			title = last.Digital[idx].Title
			link = last.Digital[idx].PDFURL
			if link == "" {
				link = last.Digital[idx].ReaderURL
			}
		}
	default:
		if len(last.Offers) > 0 {
			title, link = last.Offers[0].Title, last.Offers[0].URL
		} else if len(last.Digital) > 0 {
			title = last.Digital[0].Title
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

func (h *Handler) handleDemoCallback(ctx context.Context, b *tgbot.Bot, update *models.Update) {
	if update.CallbackQuery == nil || update.CallbackQuery.Message.Message == nil {
		return
	}
	cb := update.CallbackQuery
	query := strings.TrimPrefix(cb.Data, "demo:")
	_, _ = b.AnswerCallbackQuery(ctx, &tgbot.AnswerCallbackQueryParams{CallbackQueryID: cb.ID})
	h.executeSearch(ctx, b, cb.From.ID, cb.Message.Message.Chat.ID, query)
}

func searchListKeyboard(res domain.SearchResult, cityFilter, langFilter string) *models.InlineKeyboardMarkup {
	offers, digitals := FilterResultByLang(res, langFilter)
	var rows [][]models.InlineKeyboardButton

	num := 0
	for _, io := range offers {
		if num >= 6 {
			break
		}
		num++
		prefix := ""
		if t := langTag(io.Offer.Language); t != "" {
			prefix = "[" + t + "] "
		}
		label := fmt.Sprintf("%d. %s%s", num, prefix, truncate(io.Offer.Title, 28))
		if io.Offer.PriceBYN != "" {
			label += " · " + io.Offer.PriceBYN + " BYN"
		}
		rows = append(rows, []models.InlineKeyboardButton{{
			Text:         label,
			CallbackData: fmt.Sprintf("pick:o:%d", io.Index),
		}})
	}

	shownDig := 0
	for _, id := range digitals {
		if shownDig >= 3 {
			break
		}
		shownDig++
		num++
		label := fmt.Sprintf("%d. [PDF/Текст] %s", num, truncate(id.Book.Title, 28))
		rows = append(rows, []models.InlineKeyboardButton{{
			Text:         label,
			CallbackData: fmt.Sprintf("pick:d:%d", id.Index),
		}})
	}

	var filterRow []models.InlineKeyboardButton
	if langFilter == domain.LangEN {
		filterRow = append(filterRow, models.InlineKeyboardButton{Text: "Все языки", CallbackData: "lang:" + domain.LangAll})
	} else {
		filterRow = append(filterRow, models.InlineKeyboardButton{Text: "Только оригинал (EN)", CallbackData: "lang:" + domain.LangEN})
	}
	if cityFilter == domain.CityMinsk {
		filterRow = append(filterRow, models.InlineKeyboardButton{Text: "Вся Беларусь", CallbackData: "city:" + domain.CityBelarus})
	} else {
		filterRow = append(filterRow, models.InlineKeyboardButton{Text: "Только Минск", CallbackData: "city:" + domain.CityMinsk})
	}
	rows = append(rows, filterRow)

	return &models.InlineKeyboardMarkup{InlineKeyboard: rows}
}

func offerDetailKeyboard(offerIdx int, cityFilter string) *models.InlineKeyboardMarkup {
	var cityBtn models.InlineKeyboardButton
	if cityFilter == domain.CityMinsk {
		cityBtn = models.InlineKeyboardButton{
			Text:         "Показать всю Беларусь",
			CallbackData: fmt.Sprintf("pick:city:%s:%d", domain.CityBelarus, offerIdx),
		}
	} else {
		cityBtn = models.InlineKeyboardButton{
			Text:         "Только Минск",
			CallbackData: fmt.Sprintf("pick:city:%s:%d", domain.CityMinsk, offerIdx),
		}
	}
	return &models.InlineKeyboardMarkup{
		InlineKeyboard: [][]models.InlineKeyboardButton{
			{
				{Text: "Назад к списку", CallbackData: "list:back"},
				{Text: "В избранное", CallbackData: fmt.Sprintf("fav:o:%d", offerIdx)},
			},
			{cityBtn},
		},
	}
}

func digitalDetailKeyboard(digIdx int) *models.InlineKeyboardMarkup {
	return &models.InlineKeyboardMarkup{
		InlineKeyboard: [][]models.InlineKeyboardButton{{
			{Text: "Назад к списку", CallbackData: "list:back"},
			{Text: "В избранное", CallbackData: fmt.Sprintf("fav:d:%d", digIdx)},
		}},
	}
}

func startKeyboard(city, lang string) *models.InlineKeyboardMarkup {
	var langBtn, cityBtn models.InlineKeyboardButton
	if lang == domain.LangEN {
		langBtn = models.InlineKeyboardButton{Text: "Язык: только EN (переключить)", CallbackData: "lang:" + domain.LangAll}
	} else {
		langBtn = models.InlineKeyboardButton{Text: "Язык: все (вкл. EN)", CallbackData: "lang:" + domain.LangEN}
	}
	if city == domain.CityBelarus {
		cityBtn = models.InlineKeyboardButton{Text: "Регион: вся Беларусь", CallbackData: "city:" + domain.CityMinsk}
	} else {
		cityBtn = models.InlineKeyboardButton{Text: "Регион: Минск", CallbackData: "city:" + domain.CityBelarus}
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

func cityKeyboard() *models.InlineKeyboardMarkup {
	return &models.InlineKeyboardMarkup{
		InlineKeyboard: [][]models.InlineKeyboardButton{{
			{Text: "Минск", CallbackData: "city:" + domain.CityMinsk},
			{Text: "Вся Беларусь", CallbackData: "city:" + domain.CityBelarus},
		}},
	}
}

func langKeyboard() *models.InlineKeyboardMarkup {
	return &models.InlineKeyboardMarkup{
		InlineKeyboard: [][]models.InlineKeyboardButton{{
			{Text: "Все языки", CallbackData: "lang:" + domain.LangAll},
			{Text: "Только оригинал (EN)", CallbackData: "lang:" + domain.LangEN},
		}},
	}
}
