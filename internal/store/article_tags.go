package store

import (
	"context"
	"strings"
)

// AddArticleTag adds a single tag (lowercased, trimmed). Idempotent: hitting
// the primary key returns no error and no row added.
func (s *Store) AddArticleTag(ctx context.Context, userID, articleID int64, tag string) error {
	t := normalizeTag(tag)
	if t == "" {
		return nil
	}
	_, err := s.DB.ExecContext(ctx,
		`INSERT OR IGNORE INTO article_tags (user_id, article_id, tag, created_at)
		 VALUES (?, ?, ?, ?)`,
		userID, articleID, t, s.nowUnix())
	return err
}

// RemoveArticleTag deletes one tag from one article (user-scoped).
func (s *Store) RemoveArticleTag(ctx context.Context, userID, articleID int64, tag string) error {
	t := normalizeTag(tag)
	if t == "" {
		return nil
	}
	_, err := s.DB.ExecContext(ctx,
		`DELETE FROM article_tags WHERE user_id = ? AND article_id = ? AND tag = ?`,
		userID, articleID, t)
	return err
}

// ListArticleTags returns the user's tags on a single article.
func (s *Store) ListArticleTags(ctx context.Context, userID, articleID int64) ([]string, error) {
	return queryColumn[string](ctx, s.DB,
		`SELECT tag FROM article_tags WHERE user_id = ? AND article_id = ? ORDER BY tag`,
		userID, articleID)
}

// ListUserTags returns every distinct tag the user has ever applied, with the
// count of articles carrying each. Used to populate a "Tags" sidebar list.
func (s *Store) ListUserTags(ctx context.Context, userID int64) ([]TagWithCount, error) {
	return queryAll(ctx, s.DB, func(r scannable) (TagWithCount, error) {
		var t TagWithCount
		err := r.Scan(&t.Tag, &t.Count)
		return t, err
	}, `SELECT tag, COUNT(*) FROM article_tags WHERE user_id = ? GROUP BY tag ORDER BY tag`, userID)
}

// TagWithCount is a tag + how many articles carry it (for this user).
type TagWithCount struct {
	Tag   string `json:"tag"`
	Count int    `json:"count"`
}

// normalizeTag lowercases, trims, and collapses internal whitespace so
// "AI ", " ai", and "Ai" all become "ai".
func normalizeTag(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return ""
	}
	return strings.Join(strings.Fields(s), " ")
}
