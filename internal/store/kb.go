package store

import (
	"context"
	"strings"
	"unicode"

	"helpdesk-ai/internal/models"
)

const kbCols = `id, title, body, tags, author_id, created_at, updated_at`

func scanKB(r rowScanner) (models.KBArticle, error) {
	var a models.KBArticle
	err := r.Scan(&a.ID, &a.Title, &a.Body, &a.Tags, &a.AuthorID, &a.CreatedAt, &a.UpdatedAt)
	return a, notFound(err)
}

// CreateKBArticle inserts an article.
func (s *Store) CreateKBArticle(ctx context.Context, title, body string, tags []string, authorID *int64) (models.KBArticle, error) {
	if tags == nil {
		tags = []string{}
	}
	return scanKB(s.db.QueryRow(ctx, `INSERT INTO kb_articles (title, body, tags, author_id)
		VALUES ($1, $2, $3, $4) RETURNING `+kbCols, title, body, tags, authorID))
}

// KBArticleByID loads an article.
func (s *Store) KBArticleByID(ctx context.Context, id int64) (models.KBArticle, error) {
	return scanKB(s.db.QueryRow(ctx, `SELECT `+kbCols+` FROM kb_articles WHERE id = $1`, id))
}

// UpdateKBArticle replaces an article's content.
func (s *Store) UpdateKBArticle(ctx context.Context, id int64, title, body string, tags []string) (models.KBArticle, error) {
	if tags == nil {
		tags = []string{}
	}
	return scanKB(s.db.QueryRow(ctx, `UPDATE kb_articles SET title = $2, body = $3, tags = $4, updated_at = now()
		WHERE id = $1 RETURNING `+kbCols, id, title, body, tags))
}

// DeleteKBArticle removes an article.
func (s *Store) DeleteKBArticle(ctx context.Context, id int64) error {
	tag, err := s.db.Exec(ctx, `DELETE FROM kb_articles WHERE id = $1`, id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// ListKBArticles lists articles newest first (without bodies).
func (s *Store) ListKBArticles(ctx context.Context, limit, offset int) ([]models.KBArticle, int, error) {
	var total int
	if err := s.db.QueryRow(ctx, `SELECT count(*) FROM kb_articles`).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.db.Query(ctx, `SELECT id, title, '', tags, author_id, created_at, updated_at
		FROM kb_articles ORDER BY updated_at DESC, id DESC LIMIT $1 OFFSET $2`, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []models.KBArticle{}
	for rows.Next() {
		a, err := scanKB(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, a)
	}
	return out, total, rows.Err()
}

// SearchKB runs a full-text search (GIN index on kb_articles.search) using
// web-search syntax ("refund -annual", "\"reset password\"") and returns the
// best matches with a highlighted snippet. Words are OR-ed when the strict
// AND query finds nothing, so natural-language questions still match.
func (s *Store) SearchKB(ctx context.Context, query string, limit int) ([]models.KBArticle, error) {
	const q = `
		WITH strict AS (SELECT websearch_to_tsquery('english', $1) AS q),
		loose AS (SELECT websearch_to_tsquery('english', $3) AS q),
		chosen AS (
			SELECT CASE WHEN EXISTS (SELECT 1 FROM kb_articles, strict WHERE search @@ strict.q)
			THEN (SELECT q FROM strict) ELSE (SELECT q FROM loose) END AS q
		)
		SELECT a.id, a.title, a.tags, a.author_id, a.created_at, a.updated_at,
		       ts_headline('english', a.body, chosen.q, 'MaxWords=35, MinWords=15, MaxFragments=1'),
		       ts_rank(a.search, chosen.q)
		FROM kb_articles a, chosen
		WHERE a.search @@ chosen.q
		ORDER BY ts_rank(a.search, chosen.q) DESC, a.id
		LIMIT $2`
	rows, err := s.db.Query(ctx, q, query, limit, orQuery(query))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.KBArticle{}
	for rows.Next() {
		var a models.KBArticle
		if err := rows.Scan(&a.ID, &a.Title, &a.Tags, &a.AuthorID, &a.CreatedAt, &a.UpdatedAt, &a.Snippet, &a.Rank); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// orQuery turns free text into "word or word or word" for websearch_to_tsquery.
func orQuery(text string) string {
	words := strings.FieldsFunc(text, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	return strings.Join(words, " or ")
}
