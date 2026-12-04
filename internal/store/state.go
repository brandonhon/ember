package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// SetRead marks an article (or many articles) read/unread for the user.
func (s *Store) SetRead(ctx context.Context, userID int64, articleIDs []int64, read bool) error {
	return s.setStateFlag(ctx, userID, articleIDs, "is_read", "read_at", read)
}

// MarkReadWithSiblings marks the given articles read AND every still-unread
// cross-feed dedup sibling of theirs (same cluster_id, or same title_fingerprint
// within 48h). The list/badge views suppress all but the lowest-id copy of a
// duplicated story, so a plain SetRead of the *visible* cards leaves the hidden
// siblings unread — and since the suppressor now respects read state, those
// siblings resurface the moment their winner is read. "Mark all read" means the
// user is done with the story regardless of which feed's copy they saw, so we
// sweep the whole cluster. Scoped to the user's subscriptions (authz), matching
// SetRead/MarkAllRead. Source ids are held to the same access rule as
// setStateFlag (subscribed or shared-to-me): an unseen source would let a
// caller learn a foreign article's title/URL from which siblings flip.
// No-op for an empty id list.
func (s *Store) MarkReadWithSiblings(ctx context.Context, userID int64, articleIDs []int64) error {
	if len(articleIDs) == 0 {
		return nil
	}
	ph := strings.TrimSuffix(strings.Repeat("?,", len(articleIDs)), ",")
	q := fmt.Sprintf(`
INSERT INTO article_state (user_id, article_id, is_read, read_at)
SELECT ?, a.id, 1, ?
FROM articles a
JOIN subscriptions sub ON sub.feed_id = a.feed_id AND sub.user_id = ?
LEFT JOIN article_state st ON st.article_id = a.id AND st.user_id = ?
WHERE IFNULL(st.is_read,0) = 0 AND (
	a.id IN (%s)
	OR EXISTS (
		SELECT 1 FROM articles src
		WHERE src.id IN (%s) AND (
			EXISTS (SELECT 1 FROM subscriptions s0 WHERE s0.feed_id = src.feed_id AND s0.user_id = ?)
			OR EXISTS (SELECT 1 FROM shares sh WHERE sh.article_id = src.id AND sh.to_user = ?)
		) AND (
			(src.cluster_id = a.cluster_id AND a.cluster_id <> '')
			OR (src.title_fingerprint = a.title_fingerprint AND a.title_fingerprint <> ''
				AND ABS(IFNULL(src.published_at,0) - IFNULL(a.published_at,0)) < 172800)
		)
	)
)
ON CONFLICT(user_id, article_id) DO UPDATE SET is_read = 1, read_at = excluded.read_at
WHERE article_state.is_read = 0`, ph, ph)
	args := []any{userID, s.nowUnix(), userID, userID}
	for _, id := range articleIDs {
		args = append(args, id)
	}
	for _, id := range articleIDs {
		args = append(args, id)
	}
	args = append(args, userID, userID)
	_, err := s.DB.ExecContext(ctx, q, args...)
	return err
}

// SetStarred toggles the star flag for a single article.
func (s *Store) SetStarred(ctx context.Context, userID, articleID int64, starred bool) error {
	return s.setStateFlag(ctx, userID, []int64{articleID}, "is_starred", "starred_at", starred)
}

// SetLater toggles the read-later flag for a single article.
func (s *Store) SetLater(ctx context.Context, userID, articleID int64, later bool) error {
	return s.setStateFlag(ctx, userID, []int64{articleID}, "is_later", "", later)
}

// MarkBoardRead marks every article on the board as read for the user. The
// board must belong to the user (otherwise this is a no-op).
func (s *Store) MarkBoardRead(ctx context.Context, userID, boardID int64) (int64, error) {
	q := `
INSERT INTO article_state (user_id, article_id, is_read, read_at)
SELECT ?, a.id, 1, ?
FROM articles a
JOIN board_articles ba ON ba.article_id = a.id
JOIN boards b ON b.id = ba.board_id AND b.user_id = ? AND b.id = ?
LEFT JOIN article_state st ON st.article_id = a.id AND st.user_id = ?
WHERE IFNULL(st.is_read,0) = 0
ON CONFLICT(user_id, article_id) DO UPDATE SET is_read = 1, read_at = excluded.read_at
WHERE article_state.is_read = 0`
	res, err := s.DB.ExecContext(ctx, q, userID, s.nowUnix(), userID, boardID, userID)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// MarkAllRead marks every article in scope as read for the user. Pass 0 to a
// scope filter to omit it (e.g. category=0, feed=0 means mark-all-read globally).
// freshAfter limits to articles published at or after that time (used for the
// "fresh"/"today" view).
//
// It must only touch what the list it clears actually shows, or an article the
// user never saw unread is silently marked read. So it applies the same
// muted-feed rule and summary gate as buildArticleFilter, and callers pass the
// same onlySummarized/summaryGraceBefore the list handler resolves. Dedup is
// deliberately NOT applied: a hidden duplicate left unread would resurface
// the moment its visible copy is read.
func (s *Store) MarkAllRead(ctx context.Context, userID, feedID, categoryID, freshAfter int64, onlySummarized bool, summaryGraceBefore int64) (int64, error) {
	// Insert/update state rows for every article in scope that isn't already
	// marked read. UPSERT.
	q := `
INSERT INTO article_state (user_id, article_id, is_read, read_at)
SELECT ?, a.id, 1, ?
FROM articles a
JOIN subscriptions s ON s.feed_id = a.feed_id AND s.user_id = ?
LEFT JOIN article_state st ON st.article_id = a.id AND st.user_id = ?
WHERE IFNULL(st.is_read,0) = 0`
	now := s.nowUnix()
	args := []any{userID, now, userID, userID}
	if feedID > 0 {
		q += " AND a.feed_id = ?"
		args = append(args, feedID)
	}
	if categoryID > 0 {
		q += " AND s.category_id = ?"
		args = append(args, categoryID)
	}
	if freshAfter > 0 {
		q += " AND IFNULL(a.published_at,0) >= ?"
		args = append(args, freshAfter)
	}
	if onlySummarized {
		gate, gateArgs := summaryGate("a", summaryGraceBefore)
		q += " AND " + gate
		args = append(args, gateArgs...)
	}
	// Muted feeds are hidden from every list except their own feed view.
	if feedID == 0 {
		q += " AND s.muted = 0"
	}
	q += `
ON CONFLICT(user_id, article_id) DO UPDATE SET is_read = 1, read_at = excluded.read_at
WHERE article_state.is_read = 0`
	res, err := s.DB.ExecContext(ctx, q, args...)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// GetState returns the user's state row for an article. Missing rows return a
// zero ArticleState (all flags false), not ErrNotFound.
func (s *Store) GetState(ctx context.Context, userID, articleID int64) (struct {
	IsRead    bool
	IsStarred bool
	IsLater   bool
	ReadAt    int64
	StarredAt int64
}, error,
) {
	var out struct {
		IsRead    bool
		IsStarred bool
		IsLater   bool
		ReadAt    int64
		StarredAt int64
	}
	var ir, is, il int
	var ra, sa int64
	err := s.DB.QueryRowContext(ctx, `
		SELECT is_read, is_starred, is_later, IFNULL(read_at,0), IFNULL(starred_at,0)
		FROM article_state WHERE user_id = ? AND article_id = ?`,
		userID, articleID).Scan(&ir, &is, &il, &ra, &sa)
	if errors.Is(err, sql.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	out.IsRead, out.IsStarred, out.IsLater = ir == 1, is == 1, il == 1
	out.ReadAt, out.StarredAt = ra, sa
	return out, nil
}

func (s *Store) setStateFlag(ctx context.Context, userID int64, articleIDs []int64, flagCol, timeCol string, on bool) error {
	if len(articleIDs) == 0 {
		return nil
	}
	now := s.nowUnix()
	flagVal := 0
	if on {
		flagVal = 1
	}
	placeholders := make([]string, len(articleIDs))
	args := []any{}
	for i, id := range articleIDs {
		placeholders[i] = "(?, ?, ?, ?)"
		args = append(args, userID, id, flagVal, now)
	}

	// Build the SET clause: always update flagCol; update timeCol when turning on.
	setExpr := flagCol + " = excluded." + flagCol
	if timeCol != "" {
		setExpr += ", " + timeCol + " = CASE WHEN excluded." + flagCol +
			" = 1 THEN excluded." + timeCol + " ELSE article_state." + timeCol + " END"
	}

	// Authorization gate: only write state for articles the user is actually
	// subscribed to, or that were shared to them (the Shared view lists those
	// even from feeds they don't follow, so read/star must work there too).
	// Without the EXISTS check a user could write article_state rows for any
	// article ID (existence oracle + count pollution). Mirror the access rule
	// in GetArticleForUser.
	// The column-list still names a timestamp column even for is_later (timeCol
	// == ""); read_at is the harmless filler there.
	// SQLite auto-names VALUES columns column1..columnN; it does not support
	// the PostgreSQL `AS v(col,...)` alias list, so reference them positionally:
	// column1=user_id, column2=article_id, column3=flag_val, column4=ts.
	q := fmt.Sprintf(`
INSERT INTO article_state (user_id, article_id, %s, %s)
SELECT v.column1, v.column2, v.column3, v.column4
FROM (VALUES %s) AS v
WHERE EXISTS (
	SELECT 1 FROM subscriptions sub
	JOIN articles a ON a.feed_id = sub.feed_id
	WHERE a.id = v.column2 AND sub.user_id = v.column1
) OR EXISTS (
	SELECT 1 FROM shares sh
	WHERE sh.article_id = v.column2 AND sh.to_user = v.column1
)
ON CONFLICT(user_id, article_id) DO UPDATE SET %s`,
		flagCol, ifEmpty(timeCol, "read_at"), strings.Join(placeholders, ","), setExpr)

	_, err := s.DB.ExecContext(ctx, q, args...)
	return err
}

func ifEmpty(a, b string) string {
	if a == "" {
		return b
	}
	return a
}
