package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/IvanNas-cmd/bookfinder-by/internal/domain"
)

// PostgresStore provides search caching (JSONB + TTL), user city preferences, and favorites in PostgreSQL.
type PostgresStore struct {
	pool *pgxpool.Pool
}

// NewPostgres connects to PostgreSQL via pgxpool, verifies connectivity, and ensures schema migrations.
func NewPostgres(ctx context.Context, databaseURL string) (*PostgresStore, error) {
	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, fmt.Errorf("parse postgres config: %w", err)
	}
	cfg.MaxConns = 10
	cfg.MinConns = 1
	cfg.MaxConnLifetime = 30 * time.Minute

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("connect postgres: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping postgres: %w", err)
	}

	s := &PostgresStore{pool: pool}
	if err := s.migrate(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return s, nil
}

// Close releases all pooled database connections.
func (s *PostgresStore) Close() {
	s.pool.Close()
}

// Ping verifies PostgreSQL connectivity for health checks.
func (s *PostgresStore) Ping(ctx context.Context) error {
	return s.pool.Ping(ctx)
}

// DeleteExpiredCache removes expired rows from search_cache and returns the deleted count.
func (s *PostgresStore) DeleteExpiredCache(ctx context.Context) (int64, error) {
	tag, err := s.pool.Exec(ctx, `DELETE FROM search_cache WHERE expires_at < NOW()`)
	if err != nil {
		return 0, fmt.Errorf("delete expired cache: %w", err)
	}
	return tag.RowsAffected(), nil
}

func (s *PostgresStore) migrate(ctx context.Context) error {
	const schema = `
CREATE TABLE IF NOT EXISTS search_cache (
	query_key TEXT PRIMARY KEY,
	payload_json JSONB NOT NULL,
	expires_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_search_cache_expires_at ON search_cache (expires_at);

CREATE TABLE IF NOT EXISTS user_prefs (
	user_id BIGINT PRIMARY KEY,
	city TEXT NOT NULL DEFAULT 'minsk',
	lang TEXT NOT NULL DEFAULT 'all'
);
ALTER TABLE user_prefs ADD COLUMN IF NOT EXISTS lang TEXT NOT NULL DEFAULT 'all';

CREATE TABLE IF NOT EXISTS favorites (
	id BIGSERIAL PRIMARY KEY,
	user_id BIGINT NOT NULL,
	title TEXT NOT NULL,
	url TEXT NOT NULL,
	created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	UNIQUE (user_id, url)
);
CREATE INDEX IF NOT EXISTS idx_favorites_user_created ON favorites (user_id, created_at DESC);`

	if _, err := s.pool.Exec(ctx, schema); err != nil {
		return fmt.Errorf("migrate postgres: %w", err)
	}
	return nil
}

func normalizeKey(query string) string {
	lower := strings.ToLower(strings.Join(strings.Fields(strings.TrimSpace(query)), " "))
	return strings.ReplaceAll(lower, "ё", "е")
}

func cacheKey(query string) string {
	return "v2:" + normalizeKey(query)
}

// GetCachedSearch returns a cached SearchResult if present and unexpired.
func (s *PostgresStore) GetCachedSearch(ctx context.Context, query string) (domain.SearchResult, bool, error) {
	key := cacheKey(query)
	var raw []byte
	err := s.pool.QueryRow(
		ctx,
		`SELECT payload_json FROM search_cache WHERE query_key = $1 AND expires_at > NOW()`,
		key,
	).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.SearchResult{}, false, nil
	}
	if err != nil {
		return domain.SearchResult{}, false, fmt.Errorf("query search_cache: %w", err)
	}
	var res domain.SearchResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return domain.SearchResult{}, false, fmt.Errorf("unmarshal cached search: %w", err)
	}
	res.FromCache = true
	return res, true, nil
}

// PutCachedSearch upserts a SearchResult into PostgreSQL JSONB cache with the given TTL.
func (s *PostgresStore) PutCachedSearch(ctx context.Context, query string, res domain.SearchResult, ttl time.Duration) error {
	key := cacheKey(query)
	res.FromCache = false
	data, err := json.Marshal(res)
	if err != nil {
		return fmt.Errorf("marshal search result: %w", err)
	}
	_, err = s.pool.Exec(
		ctx,
		`INSERT INTO search_cache (query_key, payload_json, expires_at)
		 VALUES ($1, $2::jsonb, NOW() + make_interval(secs => $3))
		 ON CONFLICT (query_key)
		 DO UPDATE SET payload_json = EXCLUDED.payload_json, expires_at = EXCLUDED.expires_at`,
		key, data, ttl.Seconds(),
	)
	if err != nil {
		return fmt.Errorf("upsert search_cache: %w", err)
	}
	return nil
}

// GetUserCity returns the user's preferred city filter (defaults to Minsk).
func (s *PostgresStore) GetUserCity(ctx context.Context, userID int64) (string, error) {
	var city string
	err := s.pool.QueryRow(ctx, `SELECT city FROM user_prefs WHERE user_id = $1`, userID).Scan(&city)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.CityMinsk, nil
	}
	if err != nil {
		return domain.CityMinsk, fmt.Errorf("get user city: %w", err)
	}
	return city, nil
}

// SetUserCity persists the user's preferred city filter.
func (s *PostgresStore) SetUserCity(ctx context.Context, userID int64, city string) error {
	if city != domain.CityMinsk && city != domain.CityBelarus {
		city = domain.CityMinsk
	}
	_, err := s.pool.Exec(
		ctx,
		`INSERT INTO user_prefs (user_id, city)
		 VALUES ($1, $2)
		 ON CONFLICT (user_id) DO UPDATE SET city = EXCLUDED.city`,
		userID, city,
	)
	if err != nil {
		return fmt.Errorf("set user city: %w", err)
	}
	return nil
}

// GetUserLang returns the user's preferred book language filter ("all" or "en").
func (s *PostgresStore) GetUserLang(ctx context.Context, userID int64) (string, error) {
	var lang string
	err := s.pool.QueryRow(ctx, `SELECT lang FROM user_prefs WHERE user_id = $1`, userID).Scan(&lang)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.LangAll, nil
	}
	if err != nil {
		return domain.LangAll, fmt.Errorf("get user lang: %w", err)
	}
	if lang != domain.LangEN {
		return domain.LangAll, nil
	}
	return lang, nil
}

// SetUserLang persists the user's preferred language filter ("all" or "en").
func (s *PostgresStore) SetUserLang(ctx context.Context, userID int64, lang string) error {
	if lang != domain.LangEN {
		lang = domain.LangAll
	}
	_, err := s.pool.Exec(
		ctx,
		`INSERT INTO user_prefs (user_id, lang)
		 VALUES ($1, $2)
		 ON CONFLICT (user_id) DO UPDATE SET lang = EXCLUDED.lang`,
		userID, lang,
	)
	if err != nil {
		return fmt.Errorf("set user lang: %w", err)
	}
	return nil
}

// AddFavorite saves a book to the user's favorites (idempotent by URL).
func (s *PostgresStore) AddFavorite(ctx context.Context, userID int64, title, url string) error {
	_, err := s.pool.Exec(
		ctx,
		`INSERT INTO favorites (user_id, title, url)
		 VALUES ($1, $2, $3)
		 ON CONFLICT (user_id, url) DO NOTHING`,
		userID, strings.TrimSpace(title), strings.TrimSpace(url),
	)
	if err != nil {
		return fmt.Errorf("add favorite: %w", err)
	}
	return nil
}

// ListFavorites returns up to limit most recently saved books for the user.
func (s *PostgresStore) ListFavorites(ctx context.Context, userID int64, limit int) ([]domain.FavoriteBook, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := s.pool.Query(
		ctx,
		`SELECT id, title, url FROM favorites WHERE user_id = $1 ORDER BY created_at DESC, id DESC LIMIT $2`,
		userID, limit,
	)
	if err != nil {
		return nil, fmt.Errorf("list favorites: %w", err)
	}
	defer rows.Close()

	var out []domain.FavoriteBook
	for rows.Next() {
		var f domain.FavoriteBook
		if err := rows.Scan(&f.ID, &f.Title, &f.URL); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// DeleteFavorite deletes one saved book belonging to userID and reports whether a row was removed.
func (s *PostgresStore) DeleteFavorite(ctx context.Context, userID, favID int64) (bool, error) {
	tag, err := s.pool.Exec(
		ctx,
		`DELETE FROM favorites WHERE id = $1 AND user_id = $2`,
		favID, userID,
	)
	if err != nil {
		return false, fmt.Errorf("delete favorite: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}
