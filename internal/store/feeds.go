package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/brandonhon/ember/internal/models"
)

// UpsertFeed inserts a feed by URL or returns the existing row. The returned
// Feed has its ID populated.
func (s *Store) UpsertFeed(ctx context.Context, f models.Feed) (models.Feed, error) {
	if f.CreatedAt == 0 {
		f.CreatedAt = s.nowUnix()
	}
	if f.FetchInterval == 0 {
		f.FetchInterval = 1800
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return models.Feed{}, err
	}
	defer func() { _ = tx.Rollback() }()

	row := tx.QueryRowContext(ctx, `SELECT id FROM feeds WHERE url = ?`, f.URL)
	var id int64
	if err := row.Scan(&id); err == nil {
		f.ID = id
		if err := tx.Commit(); err != nil {
			return models.Feed{}, err
		}
		return s.GetFeed(ctx, id)
	} else if !errors.Is(err, sql.ErrNoRows) {
		return models.Feed{}, err
	}

	res, err := tx.ExecContext(ctx, `
		INSERT INTO feeds (url, site_url, title, favicon_url, etag, last_modified,
			last_fetched, next_fetch, fetch_interval, error_count, last_error, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		f.URL, nullable(f.SiteURL), f.Title, nullable(f.FaviconURL),
		nullable(f.ETag), nullable(f.LastModified),
		nullableInt(f.LastFetched), nullableInt(f.NextFetch),
		f.FetchInterval, f.ErrorCount, nullable(f.LastError), f.CreatedAt)
	if err != nil {
		return models.Feed{}, err
	}
	newID, err := res.LastInsertId()
	if err != nil {
		return models.Feed{}, err
	}
	f.ID = newID
	if err := tx.Commit(); err != nil {
		return models.Feed{}, err
	}
	return f, nil
}

// GetFeed returns a feed by id.
func (s *Store) GetFeed(ctx context.Context, id int64) (models.Feed, error) {
	row := s.DB.QueryRowContext(ctx, `
		SELECT id, url, IFNULL(site_url,''), title, IFNULL(favicon_url,''),
		       IFNULL(etag,''), IFNULL(last_modified,''),
		       IFNULL(last_fetched,0), IFNULL(next_fetch,0),
		       fetch_interval, error_count, IFNULL(last_error,''), created_at
		FROM feeds WHERE id = ?`, id)
	return scanFeed(row)
}

// FeedsDue returns all feeds whose next_fetch is at or before the cutoff (or
// is NULL — i.e. never fetched). Used by the poller. Feeds without a subscriber
// are skipped: they exist only to preserve referenced articles (see
// orphanFeedWhere), or are strays nobody reads. So are feeds with nothing to
// fetch: email inboxes (kind='email') and synthetic non-http(s) feeds such as
// the TT-RSS import feed.
func (s *Store) FeedsDue(ctx context.Context, cutoff int64, limit int) ([]models.Feed, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := s.DB.QueryContext(ctx, `
		SELECT id, url, IFNULL(site_url,''), title, IFNULL(favicon_url,''),
		       IFNULL(etag,''), IFNULL(last_modified,''),
		       IFNULL(last_fetched,0), IFNULL(next_fetch,0),
		       fetch_interval, error_count, IFNULL(last_error,''), created_at
		FROM feeds
		WHERE (next_fetch IS NULL OR next_fetch <= ?)
		  AND EXISTS (SELECT 1 FROM subscriptions s WHERE s.feed_id = feeds.id)
		  AND kind = 'rss'
		  AND (url LIKE 'http://%' OR url LIKE 'https://%')
		ORDER BY IFNULL(next_fetch,0)
		LIMIT ?`, cutoff, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []models.Feed
	for rows.Next() {
		f, err := scanFeed(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// UpdateFeedFetchPatch records the result of a poll cycle.
type UpdateFeedFetchPatch struct {
	ETag         *string
	LastModified *string
	LastFetched  int64
	NextFetch    int64
	ErrorCount   int
	LastError    string
	Title        *string
	SiteURL      *string
	FaviconURL   *string
	// FetchInterval is the adaptive interval (seconds) to persist as the base
	// for the next computation. 0 leaves the stored value unchanged.
	FetchInterval int64
}

// UpdateFeedFetch updates fetch bookkeeping fields for a feed.
func (s *Store) UpdateFeedFetch(ctx context.Context, feedID int64, p UpdateFeedFetchPatch) error {
	sets := []string{
		"last_fetched = ?", "next_fetch = ?", "error_count = ?", "last_error = ?",
	}
	args := []any{p.LastFetched, p.NextFetch, p.ErrorCount, nullable(p.LastError)}
	if p.ETag != nil {
		sets = append(sets, "etag = ?")
		args = append(args, nullable(*p.ETag))
	}
	if p.LastModified != nil {
		sets = append(sets, "last_modified = ?")
		args = append(args, nullable(*p.LastModified))
	}
	if p.Title != nil {
		sets = append(sets, "title = ?")
		args = append(args, *p.Title)
	}
	if p.SiteURL != nil {
		sets = append(sets, "site_url = ?")
		args = append(args, nullable(*p.SiteURL))
	}
	if p.FaviconURL != nil {
		sets = append(sets, "favicon_url = ?")
		args = append(args, nullable(*p.FaviconURL))
	}
	if p.FetchInterval > 0 {
		sets = append(sets, "fetch_interval = ?")
		args = append(args, p.FetchInterval)
	}
	args = append(args, feedID)
	res, err := s.DB.ExecContext(ctx,
		"UPDATE feeds SET "+strings.Join(sets, ", ")+" WHERE id = ?", args...)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// FeedHasArticles reports whether any article row exists for the feed. The
// poller uses it as the "ingested before" signal for the first-ingest backlog
// gate, because last_fetched is also stamped by failed fetches.
func (s *Store) FeedHasArticles(ctx context.Context, feedID int64) (bool, error) {
	var has bool
	err := s.DB.QueryRowContext(ctx,
		`SELECT EXISTS(SELECT 1 FROM articles WHERE feed_id = ?)`, feedID).Scan(&has)
	return has, err
}

// Subscribe adds a subscription for the user. If the user is already
// subscribed, returns the existing subscription.
func (s *Store) Subscribe(ctx context.Context, sub models.Subscription) (models.Subscription, error) {
	sub.CreatedAt = s.nowUnix()
	res, err := s.DB.ExecContext(ctx, `
		INSERT INTO subscriptions (user_id, feed_id, category_id, title_override, created_at)
		VALUES (?, ?, ?, ?, ?)`,
		sub.UserID, sub.FeedID, nullableInt64Ptr(sub.CategoryID),
		nullable(sub.TitleOverride), sub.CreatedAt)
	if err != nil {
		if isUniqueViolation(err) {
			return s.GetSubscription(ctx, sub.UserID, sub.FeedID)
		}
		return models.Subscription{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return models.Subscription{}, err
	}
	sub.ID = id
	return sub, nil
}

// FeedSummariesSuppressed reports whether AI summarization should be skipped for
// a feed entirely: it has at least one subscriber and NONE of them want
// summaries (issue #163).
//
// The summary lives on the shared article row, so one user opting out must not
// remove it from another — hence "suppressed" means unanimous, not "anyone
// opted out". See FeedSummarizeMode for the on-demand/all resolution among
// subscribers who DO want summaries, which deliberately inverts this to
// any-wins for the same underlying reason.
//
// It deliberately FAILS OPEN on a feed with no subscribers. handleAddFeed does
// UpsertFeed -> Subscribe -> RefreshFeed, and a feed with next_fetch NULL is
// immediately due, so a concurrent poller tick can ingest a feed in the window
// before its first subscription exists. Treating "no subscribers" as suppressed
// would permanently stamp those articles excluded.
func (s *Store) FeedSummariesSuppressed(ctx context.Context, feedID int64) (bool, error) {
	var total, wanting int
	err := s.reader().QueryRowContext(ctx, `
		SELECT COUNT(*), COALESCE(SUM(summarize), 0)
		FROM subscriptions WHERE feed_id = ?`, feedID).Scan(&total, &wanting)
	if err != nil {
		return false, err
	}
	return total > 0 && wanting == 0, nil
}

// FeedSummarizeMode returns the effective summarization mode for a feed: ModeAll
// if ANY subscriber wants every article summarized, else ModeOnDemand. A
// subscriber wants ModeAll when their summarize_mode is 'all', or is "" (inherit)
// while the server-wide mode is 'all'. An opted-out subscriber (summarize = 0)
// never counts toward ModeAll, regardless of their summarize_mode — the hard
// opt-out still wins, so their vote is excluded rather than merely outvoted.
//
// Any-wins, where FeedSummariesSuppressed is unanimity-wins, and for the same
// underlying reason: the summary lives on the shared article row. One user
// choosing on-demand must not take away a summary another user asked for, just
// as one user opting out must not.
//
// Fails open to globalMode on a feed with no subscribers, matching
// FeedSummariesSuppressed — handleAddFeed's UpsertFeed → Subscribe → RefreshFeed
// sequence leaves a window where the poller can ingest before the first
// subscription exists.
func (s *Store) FeedSummarizeMode(ctx context.Context, feedID int64, globalMode string) (string, error) {
	var total, wantAll int
	err := s.reader().QueryRowContext(ctx, `
		SELECT COUNT(*),
		       COALESCE(SUM(CASE WHEN summarize = 1
		                          AND (summarize_mode = 'all'
		                               OR (summarize_mode = '' AND ? = 'all'))
		                         THEN 1 ELSE 0 END), 0)
		FROM subscriptions WHERE feed_id = ?`, globalMode, feedID).Scan(&total, &wantAll)
	if err != nil {
		return globalMode, err
	}
	if total == 0 {
		return globalMode, nil
	}
	if wantAll > 0 {
		return ModeAll, nil
	}
	return ModeOnDemand, nil
}

// GetSubscription returns the user's subscription to a feed.
func (s *Store) GetSubscription(ctx context.Context, userID, feedID int64) (models.Subscription, error) {
	row := s.DB.QueryRowContext(ctx, `
		SELECT id, user_id, feed_id, category_id, IFNULL(title_override,''), muted, summarize, summarize_mode, position, created_at
		FROM subscriptions WHERE user_id = ? AND feed_id = ?`, userID, feedID)
	return scanSubscription(row)
}

// GetSubscriptionByID returns the subscription identified by sub.ID, scoped to
// the user (returns ErrNotFound on cross-user access).
func (s *Store) GetSubscriptionByID(ctx context.Context, userID, subID int64) (models.Subscription, error) {
	row := s.DB.QueryRowContext(ctx, `
		SELECT id, user_id, feed_id, category_id, IFNULL(title_override,''), muted, summarize, summarize_mode, position, created_at
		FROM subscriptions WHERE id = ? AND user_id = ?`, subID, userID)
	return scanSubscription(row)
}

// UpdateSubscriptionPatch is a sparse patch.
type UpdateSubscriptionPatch struct {
	CategoryID    *int64 // pointer-to-pointer trick: nil = leave alone, *p=0 → set NULL, *p>0 → set
	ClearCategory bool
	TitleOverride *string
	Muted         *bool
	Summarize     *bool
	// SummarizeMode is the per-subscription WHEN, distinct from Summarize's
	// WHETHER: ModeInherit (""), ModeAll, or ModeOnDemand. Empty is a real
	// value here — "no opinion, follow the server" — so it cannot be
	// expressed as a zero-means-skip string; the pointer carries the
	// difference between "set it back to inherit" and "leave it alone".
	// Validated by the caller (the API rejects anything else with a 400),
	// matching how Summarize is trusted once it has been decoded.
	SummarizeMode *string
}

// UpdateSubscription updates a subscription's category or title override.
func (s *Store) UpdateSubscription(ctx context.Context, userID, subID int64, p UpdateSubscriptionPatch) error {
	// A non-zero target category must belong to the caller. The subscriptions
	// FK only proves the category row exists, not that it's this user's — without
	// this check a user could file their subscription under another user's
	// folder id.
	if p.CategoryID != nil && *p.CategoryID > 0 {
		var ok int
		err := s.DB.QueryRowContext(ctx,
			`SELECT 1 FROM categories WHERE id = ? AND user_id = ?`, *p.CategoryID, userID).Scan(&ok)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
	}
	sets := []string{}
	args := []any{}
	switch {
	case p.ClearCategory:
		sets = append(sets, "category_id = NULL")
	case p.CategoryID != nil:
		sets = append(sets, "category_id = ?")
		args = append(args, *p.CategoryID)
	}
	if p.TitleOverride != nil {
		sets = append(sets, "title_override = ?")
		args = append(args, nullable(*p.TitleOverride))
	}
	if p.Muted != nil {
		sets = append(sets, "muted = ?")
		args = append(args, boolToInt(*p.Muted))
	}
	if p.Summarize != nil {
		sets = append(sets, "summarize = ?")
		args = append(args, boolToInt(*p.Summarize))
	}
	if p.SummarizeMode != nil {
		sets = append(sets, "summarize_mode = ?")
		args = append(args, *p.SummarizeMode)
	}
	if len(sets) == 0 {
		// Nothing to write, but an unknown or foreign id is still not found.
		_, err := s.GetSubscriptionByID(ctx, userID, subID)
		return err
	}
	args = append(args, subID, userID)
	res, err := s.DB.ExecContext(ctx,
		"UPDATE subscriptions SET "+strings.Join(sets, ", ")+" WHERE id = ? AND user_id = ?", args...)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// RepointSubscriptionFeed changes which feed a subscription points at — used
// when a user edits a feed's source URL. The subscription's title override,
// category, mute, and position are preserved; only feed_id changes. If the
// user is already subscribed to newFeedID, returns ErrConflict (the unique
// (user_id, feed_id) constraint). The previously-pointed feed is dropped if it
// is now an orphan (see orphanFeedWhere), mirroring Unsubscribe's cleanup.
func (s *Store) RepointSubscriptionFeed(ctx context.Context, userID, subID, newFeedID int64) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var oldFeedID int64
	err = tx.QueryRowContext(ctx,
		`SELECT feed_id FROM subscriptions WHERE id = ? AND user_id = ?`, subID, userID).Scan(&oldFeedID)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if oldFeedID == newFeedID {
		return nil // no-op: same feed
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE subscriptions SET feed_id = ? WHERE id = ? AND user_id = ?`,
		newFeedID, subID, userID); err != nil {
		if isUniqueViolation(err) {
			return ErrConflict
		}
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM feeds WHERE id = ? AND `+orphanFeedWhere, oldFeedID); err != nil {
		return err
	}
	return tx.Commit()
}

// Unsubscribe deletes a user's subscription to a feed. The shared feed row is
// retained if any other user is still subscribed, or if any of its articles is
// still referenced (see orphanFeedWhere).
func (s *Store) Unsubscribe(ctx context.Context, userID, subID int64) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var feedID int64
	err = tx.QueryRowContext(ctx,
		`SELECT feed_id FROM subscriptions WHERE id = ? AND user_id = ?`, subID, userID).Scan(&feedID)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM subscriptions WHERE id = ? AND user_id = ?`, subID, userID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM feeds WHERE id = ? AND `+orphanFeedWhere, feedID); err != nil {
		return err
	}
	return tx.Commit()
}

// orphanFeedWhere matches feeds that are safe to delete: no subscriber, and no
// article that anyone still holds on to (shared, starred, read-later, pinned to
// a board, or tagged). Deleting a feed cascades to its articles and from there
// to every user's shares, state, board pins and tags, so a feed that still
// carries such an article is kept — unpolled, since FeedsDue requires a
// subscriber — until SweepOrphanFeeds finds it unreferenced. The reference set
// is a non-correlated subquery so SQLite builds it once rather than per feed.
const orphanFeedWhere = `
	NOT EXISTS (SELECT 1 FROM subscriptions WHERE feed_id = feeds.id)
	AND feeds.id NOT IN (
		SELECT a.feed_id FROM articles a WHERE a.id IN (
			SELECT article_id FROM shares
			UNION SELECT article_id FROM article_state WHERE is_starred = 1 OR is_later = 1
			UNION SELECT article_id FROM board_articles
			UNION SELECT article_id FROM article_tags))`

// SweepOrphanFeeds deletes every subscriber-less feed none of whose articles is
// still referenced (see orphanFeedWhere). Run from the scheduled retention
// prune, it collects feeds kept alive at unsubscribe time once their last
// reference is gone. Returns the number of feeds deleted.
func (s *Store) SweepOrphanFeeds(ctx context.Context) (int, error) {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM feeds WHERE `+orphanFeedWhere)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

// ReorderSubscriptions assigns positions 0..N-1 to the given subscription ids
// in the order supplied. Subscriptions that belong to other users are
// silently ignored so a malicious client can't reorder another user's feeds.
func (s *Store) ReorderSubscriptions(ctx context.Context, userID int64, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	stmt, err := tx.PrepareContext(ctx,
		`UPDATE subscriptions SET position = ? WHERE id = ? AND user_id = ?`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for i, id := range ids {
		if _, err := stmt.ExecContext(ctx, i, id, userID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ListSubscriberIDs returns the user_ids subscribed to the given feed. Used
// by the poller to fan out filter application across users.
func (s *Store) ListSubscriberIDs(ctx context.Context, feedID int64) ([]int64, error) {
	rows, err := s.DB.QueryContext(ctx,
		`SELECT user_id FROM subscriptions WHERE feed_id = ?`, feedID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// ListFeedsForUser returns the user's subscriptions joined with feed metadata
// and per-feed unread counts.
//
// unreadCutoff (unix seconds) bounds the unread count to articles published
// at/after it — the sidebar passes the user's UnreadCutoff so a per-feed badge
// reflects "unread since you were last here" rather than all-time. Pass 0 to
// count regardless of age (Fever / starter-pack callers that don't want the
// window). onlySummarized gates on the summary marker when AI summarization is
// enabled, mirroring the article list so the badge never disagrees with it.
func (s *Store) ListFeedsForUser(ctx context.Context, userID, unreadCutoff int64, onlySummarized bool, summaryGraceBefore int64) ([]models.FeedWithCounts, error) {
	// Per-feed unread count: unread, non-muted, within the window, and (when AI
	// is on) summarizer-touched — the same predicate the article list applies,
	// minus the cross-feed dedup that only makes sense across feeds. The
	// `s.muted = 0` guard keeps muted subscriptions out of the per-feed (and
	// therefore the client-summed) count.
	gate := ""
	var gateArgs []any
	if onlySummarized {
		g, ga := summaryGate("a", summaryGraceBefore)
		gate = " AND " + g
		gateArgs = ga
	}
	rows, err := s.reader().QueryContext(ctx, `
		SELECT f.id, f.url, IFNULL(f.site_url,''), f.title, IFNULL(f.favicon_url,''),
		       IFNULL(f.etag,''), IFNULL(f.last_modified,''),
		       IFNULL(f.last_fetched,0), IFNULL(f.next_fetch,0),
		       f.fetch_interval, f.error_count, IFNULL(f.last_error,''), f.created_at,
		       s.id AS sub_id, s.category_id, IFNULL(s.title_override,''), s.muted, s.summarize, s.summarize_mode, s.position,
		       (SELECT COUNT(*)
		          FROM articles a
		          LEFT JOIN article_state st ON st.article_id = a.id AND st.user_id = s.user_id
		         WHERE a.feed_id = f.id
		           AND IFNULL(st.is_read,0) = 0
		           AND s.muted = 0
		           AND IFNULL(a.published_at,0) >= ?`+gate+`
		           ) AS unread
		FROM feeds f
		JOIN subscriptions s ON s.feed_id = f.id
		WHERE s.user_id = ?
		ORDER BY s.position, LOWER(IFNULL(NULLIF(s.title_override,''), f.title))`,
		// Positional: the window placeholder, then the gate's (if any), then
		// the outer user id — the gate is interpolated between them.
		append(append([]any{unreadCutoff}, gateArgs...), userID)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []models.FeedWithCounts
	for rows.Next() {
		var f models.FeedWithCounts
		var catID sql.NullInt64
		var muted, summarize int
		err := rows.Scan(
			&f.ID, &f.URL, &f.SiteURL, &f.Title, &f.FaviconURL,
			&f.ETag, &f.LastModified, &f.LastFetched, &f.NextFetch,
			&f.FetchInterval, &f.ErrorCount, &f.LastError, &f.CreatedAt,
			&f.SubscriptionID, &catID, &f.TitleOverride, &muted, &summarize, &f.SummarizeMode, &f.Position, &f.Unread,
		)
		if err != nil {
			return nil, err
		}
		if catID.Valid {
			v := catID.Int64
			f.CategoryID = &v
		}
		f.Muted = muted == 1
		f.Summarize = summarize == 1
		out = append(out, f)
	}
	return out, rows.Err()
}

func scanFeed(row scannable) (models.Feed, error) {
	var f models.Feed
	err := row.Scan(
		&f.ID, &f.URL, &f.SiteURL, &f.Title, &f.FaviconURL,
		&f.ETag, &f.LastModified, &f.LastFetched, &f.NextFetch,
		&f.FetchInterval, &f.ErrorCount, &f.LastError, &f.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return models.Feed{}, ErrNotFound
	}
	return f, err
}

func scanSubscription(row scannable) (models.Subscription, error) {
	var s models.Subscription
	var catID sql.NullInt64
	var muted, summarize int
	err := row.Scan(&s.ID, &s.UserID, &s.FeedID, &catID, &s.TitleOverride, &muted, &summarize, &s.SummarizeMode, &s.Position, &s.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return models.Subscription{}, ErrNotFound
	}
	if err != nil {
		return models.Subscription{}, err
	}
	if catID.Valid {
		v := catID.Int64
		s.CategoryID = &v
	}
	s.Muted = muted == 1
	s.Summarize = summarize == 1
	return s, nil
}

func nullableInt(v int64) any {
	if v == 0 {
		return nil
	}
	return v
}

func nullableInt64Ptr(v *int64) any {
	if v == nil {
		return nil
	}
	return *v
}
