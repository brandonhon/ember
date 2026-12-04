package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/brandonhon/ember/internal/feed"
	"github.com/brandonhon/ember/internal/models"
)

// UpsertArticle inserts an article. If an article with the same (feed_id, guid)
// already exists OR the same content_hash exists within the feed, the existing
// row is returned and no new row is inserted (dedup). Returns (article, inserted).
func (s *Store) UpsertArticle(ctx context.Context, a models.Article) (models.Article, bool, error) {
	if a.FetchedAt == 0 {
		a.FetchedAt = s.nowUnix()
	}
	if a.ContentHash == "" {
		return models.Article{}, false, errors.New("UpsertArticle: ContentHash required")
	}
	// Defensive fill for callers that bypass feed.Parse (tests, manual
	// insertions, future ingest paths). The dedup predicate runs against
	// cluster_id, so an empty value means the article won't dedup correctly.
	if a.CanonicalURL == "" && a.URL != "" {
		a.CanonicalURL = feed.CanonicalURL(a.URL)
	}
	if a.ClusterID == "" {
		a.ClusterID = feed.ClusterID(a.CanonicalURL)
	}
	if a.TitleFingerprint == "" {
		a.TitleFingerprint = feed.TitleFingerprint(a.Title)
	}

	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return models.Article{}, false, err
	}
	defer func() { _ = tx.Rollback() }()

	// Dedup #1: same (feed_id, guid).
	var existingID int64
	err = tx.QueryRowContext(ctx,
		`SELECT id FROM articles WHERE feed_id = ? AND guid = ?`, a.FeedID, a.GUID).Scan(&existingID)
	if err == nil {
		if err := tx.Commit(); err != nil {
			return models.Article{}, false, err
		}
		out, gerr := s.GetArticle(ctx, existingID)
		return out, false, gerr
	} else if !errors.Is(err, sql.ErrNoRows) {
		return models.Article{}, false, err
	}

	// Dedup #2: same content_hash within feed (catches re-published items with
	// a fresh GUID).
	err = tx.QueryRowContext(ctx,
		`SELECT id FROM articles WHERE feed_id = ? AND content_hash = ?`,
		a.FeedID, a.ContentHash).Scan(&existingID)
	if err == nil {
		if err := tx.Commit(); err != nil {
			return models.Article{}, false, err
		}
		out, gerr := s.GetArticle(ctx, existingID)
		return out, false, gerr
	} else if !errors.Is(err, sql.ErrNoRows) {
		return models.Article{}, false, err
	}

	res, err := tx.ExecContext(ctx, `
		INSERT INTO articles (feed_id, guid, url, title, author, content_html,
			content_text, summary, summary_model, image_url, published_at,
			fetched_at, content_hash, tags, canonical_url, cluster_id, title_fingerprint)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		a.FeedID, a.GUID, nullable(a.URL), a.Title, nullable(a.Author),
		nullable(a.ContentHTML), nullable(a.ContentText), nullable(a.Summary),
		nullable(a.SummaryModel), nullable(a.ImageURL),
		nullableInt(a.PublishedAt), a.FetchedAt, a.ContentHash, a.Tags,
		a.CanonicalURL, a.ClusterID, a.TitleFingerprint)
	if err != nil {
		if isUniqueViolation(err) {
			// Race: someone else inserted between our check and write. The INSERT
			// failed so this tx has no work to commit — release it explicitly and
			// propagate a rollback error (a swallowed commit/rollback failure here
			// would otherwise mask DB-level problems like context cancellation).
			if rbErr := tx.Rollback(); rbErr != nil && !errors.Is(rbErr, sql.ErrTxDone) {
				return models.Article{}, false, fmt.Errorf("UpsertArticle: rollback race path: %w", rbErr)
			}
			var id int64
			rerr := s.DB.QueryRowContext(ctx,
				`SELECT id FROM articles WHERE feed_id = ? AND guid = ?`, a.FeedID, a.GUID).Scan(&id)
			if rerr != nil {
				return models.Article{}, false, rerr
			}
			out, gerr := s.GetArticle(ctx, id)
			return out, false, gerr
		}
		return models.Article{}, false, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return models.Article{}, false, err
	}
	a.ID = id

	// Cluster read inheritance: if this new row joins a cluster a user has
	// already read — via a sibling in another feed, or an earlier copy in this
	// feed re-published under a fresh guid+content_hash — mark it read for that
	// user too. Without this, a duplicate ingested AFTER the cluster was read
	// surfaces as a new unread card: the list suppressor only hides a copy when a
	// lower-id sibling is itself unread, so an already-read winner can't hide a
	// late arrival. Mirrors MarkReadWithSiblings, which sweeps the other way.
	if a.ClusterID != "" || a.TitleFingerprint != "" {
		if _, err := tx.ExecContext(ctx, `
INSERT INTO article_state (user_id, article_id, is_read, read_at)
SELECT sub.user_id, ?, 1, ?
FROM subscriptions sub
WHERE sub.feed_id = ?
  AND EXISTS (
    SELECT 1 FROM articles sib
    JOIN subscriptions s2 ON s2.feed_id = sib.feed_id AND s2.user_id = sub.user_id
    JOIN article_state st ON st.article_id = sib.id AND st.user_id = sub.user_id AND st.is_read = 1
    WHERE sib.id <> ? AND (
      (sib.cluster_id = ? AND sib.cluster_id <> '')
      OR (sib.title_fingerprint = ? AND sib.title_fingerprint <> ''
          AND ABS(IFNULL(sib.published_at,0) - ?) < 172800)
    )
  )
ON CONFLICT(user_id, article_id) DO NOTHING`,
			id, s.nowUnix(), a.FeedID, id, a.ClusterID, a.TitleFingerprint, a.PublishedAt); err != nil {
			return models.Article{}, false, fmt.Errorf("UpsertArticle: cluster read inheritance: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return models.Article{}, false, err
	}
	return a, true, nil
}

// GetArticle returns an article by id (no per-user state).
func (s *Store) GetArticle(ctx context.Context, id int64) (models.Article, error) {
	row := s.DB.QueryRowContext(ctx, `
		SELECT id, feed_id, guid, IFNULL(url,''), title, IFNULL(author,''),
		       IFNULL(content_html,''), IFNULL(content_text,''), IFNULL(cleaned_html,''),
		       IFNULL(summary,''), IFNULL(summary_model,''),
		       IFNULL(image_url,''), IFNULL(published_at,0),
		       fetched_at, content_hash, IFNULL(tags,'')
		FROM articles WHERE id = ?`, id)
	return scanArticle(row)
}

// GetArticleForUser returns an article only if the user is subscribed to its
// feed or it was shared to them (cross-user privacy). A share can come from a
// feed the recipient doesn't follow — the Shared view lists it — so the
// subscription join is LEFT, exactly as in that view: summaryProjection reads
// `s.summarize`, and a non-subscriber's NULL falls through to the summary.
func (s *Store) GetArticleForUser(ctx context.Context, userID, articleID int64) (models.ArticleView, error) {
	row := s.DB.QueryRowContext(ctx, `
		SELECT a.id, a.feed_id, a.guid, IFNULL(a.url,''), a.title, IFNULL(a.author,''),
		       IFNULL(a.content_html,''), IFNULL(a.content_text,''), IFNULL(a.cleaned_html,''),
		       `+summaryProjection+`,
		       IFNULL(a.image_url,''), IFNULL(a.published_at,0),
		       a.fetched_at, a.content_hash, IFNULL(a.tags,''),
		       IFNULL(st.is_read,0), IFNULL(st.is_starred,0), IFNULL(st.is_later,0)
		FROM articles a
		LEFT JOIN subscriptions s ON s.feed_id = a.feed_id AND s.user_id = ?
		LEFT JOIN article_state st ON st.article_id = a.id AND st.user_id = ?
		WHERE a.id = ? AND (s.id IS NOT NULL OR EXISTS (
			SELECT 1 FROM shares sh WHERE sh.article_id = a.id AND sh.to_user = ?
		))`, userID, userID, articleID, userID)
	var v models.ArticleView
	var ir, is, il int
	err := row.Scan(&v.ID, &v.FeedID, &v.GUID, &v.URL, &v.Title, &v.Author,
		&v.ContentHTML, &v.ContentText, &v.CleanedHTML, &v.Summary, &v.SummaryModel,
		&v.ImageURL, &v.PublishedAt, &v.FetchedAt, &v.ContentHash, &v.Tags,
		&ir, &is, &il)
	if errors.Is(err, sql.ErrNoRows) {
		return models.ArticleView{}, ErrNotFound
	}
	if err != nil {
		return models.ArticleView{}, err
	}
	v.IsRead = ir == 1
	v.IsStarred = is == 1
	v.IsLater = il == 1
	return v, nil
}

// summary_model is the summarization state machine for an article. The `summary`
// TEXT column holds output only; it is NEVER the state, and an empty summary is
// not by itself terminal — that ambiguity is what made issue #198 hard to
// diagnose from the database.
//
//	NULL or ''      pending: the summarizer has not finished with this article.
//	                Hidden behind the summary gate until the grace window lapses,
//	                counted in pending_summary, re-enqueued on every poller tick.
//	'<model name>'  summarized successfully; `summary` holds the text.
//	'skipped'       attempted and failed (backend down, empty output, persist
//	                error, or the request timeout). Terminal — never retried
//	                automatically; the per-feed Resummarize action clears it.
//	'excluded'      every subscriber of the feed opted out of summaries.
//	                Cleared by ResetExcludedByFeed when someone opts back in.
//	'disabled'      finalized while summaries were switched off. Cleared by
//	                ResetDisabledSummaries when they are switched back on.
//	'deferred'      on-demand mode: not queued until a reader stars, saves, or
//	                pins the article. Cleared by RequestSummary.
//
// Every non-empty value satisfies the summary gate, so the article is visible
// and drops out of the "Summarizing N articles" count. That is why a terminal
// marker — not a NULL — is written on every give-up path.

// ClearAllSummaries clears summary_model on every article (admin-only). Used
// after a summarizer prompt change to force re-processing of existing rows.
// Returns the affected article IDs so the caller can enqueue them.
//
// The predicate excludes only 'excluded', so this also clears 'deferred' and
// 'disabled' — an undocumented fourth and fifth clearer alongside the two
// documented ones above. That's harmless: the poller re-stamps 'deferred' the
// next time it's queued, and stampPendingDisabled re-stamps 'disabled' the
// next time summaries are switched off, so both converge back to where they
// started rather than leaking a stuck row.
func (s *Store) ClearAllSummaries(ctx context.Context) ([]int64, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	rows, err := tx.QueryContext(ctx,
		`SELECT id FROM articles WHERE IFNULL(summary_model,'') <> '' AND summary_model <> 'excluded'`)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, tx.Commit()
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE articles SET summary_model = NULL, summary = '' WHERE IFNULL(summary_model,'') <> '' AND summary_model <> 'excluded'`); err != nil {
		return nil, err
	}
	return ids, tx.Commit()
}

// ListUnsummarizedIDs returns articles that have not yet been processed by
// the summarizer (summary_model is NULL or empty). Used at poller startup to
// backfill the in-memory summary queue after a restart.
func (s *Store) ListUnsummarizedIDs(ctx context.Context, limit int) ([]int64, error) {
	if limit <= 0 {
		limit = 256
	}
	rows, err := s.DB.QueryContext(ctx,
		`SELECT id FROM articles WHERE IFNULL(summary_model,'') = '' ORDER BY id DESC LIMIT ?`,
		limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// MarkUnsummarizedDisabled stamps summary_model='disabled' on every article the
// summarizer never finalized. It is the startup counterpart of the poller's
// ingest-time stamp: that write shares the poll context, so a SIGTERM landing
// between the article INSERT and the stamp leaves the row NULL forever, where
// it inflates the sidebar's pending-summary count with work nothing will ever
// do. Only NULL/empty markers are touched — a real model name, 'skipped' and
// 'excluded' all mean the article was already finalized. Returns rows healed.
func (s *Store) MarkUnsummarizedDisabled(ctx context.Context) (int64, error) {
	res, err := s.DB.ExecContext(ctx,
		`UPDATE articles SET summary_model = 'disabled' WHERE IFNULL(summary_model,'') = ''`)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// ResetDisabledSummaries clears the 'disabled' marker on every article that was
// finalized while summaries were switched off, returning their ids so the
// caller can re-enqueue them. Used when an admin turns summaries back ON: those
// articles were never offered to a model, so without this the toggle would only
// affect articles that arrive later.
//
// Deliberately narrow. 'skipped' means a real attempt failed, 'excluded' means a
// per-feed opt-out was in force, and a model name means the article is done —
// re-running any of those would burn inference the admin did not ask for.
func (s *Store) ResetDisabledSummaries(ctx context.Context) ([]int64, error) {
	rows, err := s.DB.QueryContext(ctx,
		`SELECT id FROM articles WHERE summary_model = 'disabled'`)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, nil
	}
	if _, err := s.DB.ExecContext(ctx,
		`UPDATE articles SET summary_model = NULL, summary = '' WHERE summary_model = 'disabled'`); err != nil {
		return nil, err
	}
	return ids, nil
}

// ResetExcludedByFeed clears the 'excluded' marker on a feed's articles and
// returns their ids so the caller can re-enqueue them. Used when a user turns
// AI summaries back ON for a feed (issue #163): those articles were skipped
// deliberately while the feed was opted out, so without this the toggle would
// only affect articles that arrive later.
//
// Kept separate from ResetSummariesByFeed, which resets 'skipped' (genuine
// failures). Folding the two together would let the Resummarize action burn
// inference on a feed the user is still opted out of.
func (s *Store) ResetExcludedByFeed(ctx context.Context, feedID int64) ([]int64, error) {
	rows, err := s.DB.QueryContext(ctx,
		`SELECT id FROM articles WHERE feed_id = ? AND summary_model = 'excluded'`, feedID)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, nil
	}
	if _, err := s.DB.ExecContext(ctx,
		`UPDATE articles SET summary_model = NULL, summary = '' WHERE feed_id = ? AND summary_model = 'excluded'`,
		feedID); err != nil {
		return nil, err
	}
	return ids, nil
}

// ResetAllDeferred clears the 'deferred' marker everywhere and returns the ids
// so the caller can re-enqueue them. ResetDeferredByFeed without the feed
// predicate: the server-wide twin, for an admin switching the global mode back
// to "summarize every article".
//
// This is the mode-level counterpart of ResetDisabledSummaries, and exists for
// the same reason: turning a switch back on has to act on the backlog the
// switch created, not only on articles that arrive afterwards. Backfilling one
// direction and not the other would leave an admin watching 300 existing
// articles ignore a setting they just changed.
//
// Deliberately narrow, exactly like ResetDisabledSummaries. 'skipped' means a
// real attempt failed, 'excluded' means a per-feed opt-out is in force,
// 'disabled' means summaries were switched off entirely, and a model name means
// the article is done. Only 'deferred' — "nobody has asked for this one yet" —
// is answered by a change of mode.
func (s *Store) ResetAllDeferred(ctx context.Context) ([]int64, error) {
	rows, err := s.DB.QueryContext(ctx,
		`SELECT id FROM articles WHERE summary_model = 'deferred'`)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, nil
	}
	if _, err := s.DB.ExecContext(ctx,
		`UPDATE articles SET summary_model = NULL, summary = '' WHERE summary_model = 'deferred'`); err != nil {
		return nil, err
	}
	return ids, nil
}

// ResetDeferredByFeed clears the 'deferred' marker on a feed's articles and
// returns their ids so the caller can re-enqueue them. The on-demand twin of
// ResetExcludedByFeed: those articles were left unsummarized deliberately
// while the feed resolved to on-demand, so switching the feed to "summarize
// every article" has to reach back for them. Without this the new mode would
// only affect articles that arrive later — the exact complaint the per-feed
// opt-out already had to fix once (issue #163), and a worse surprise here,
// since an on-demand feed can accumulate weeks of deferred articles before
// someone decides they want all of them after all.
//
// Kept separate from ResetExcludedByFeed for the same reason that one is kept
// separate from ResetSummariesByFeed: 'excluded' means "this user turned
// summaries off for this feed", a stronger statement than "nobody has asked
// for this one yet", and a mode change must not quietly undo it.
func (s *Store) ResetDeferredByFeed(ctx context.Context, feedID int64) ([]int64, error) {
	rows, err := s.DB.QueryContext(ctx,
		`SELECT id FROM articles WHERE feed_id = ? AND summary_model = 'deferred'`, feedID)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, nil
	}
	if _, err := s.DB.ExecContext(ctx,
		`UPDATE articles SET summary_model = NULL, summary = '' WHERE feed_id = ? AND summary_model = 'deferred'`,
		feedID); err != nil {
		return nil, err
	}
	return ids, nil
}

// ResetSummariesByFeed clears summary_model on every article in the feed
// where it currently equals 'skipped'. Returns the affected article IDs so
// the poller can re-enqueue them for a fresh summarize attempt.
func (s *Store) ResetSummariesByFeed(ctx context.Context, feedID int64) ([]int64, error) {
	rows, err := s.DB.QueryContext(ctx,
		`SELECT id FROM articles WHERE feed_id = ? AND summary_model = 'skipped'`, feedID)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, nil
	}
	if _, err := s.DB.ExecContext(ctx,
		`UPDATE articles SET summary_model = NULL, summary = '' WHERE feed_id = ? AND summary_model = 'skipped'`,
		feedID); err != nil {
		return nil, err
	}
	return ids, nil
}

// UpdateSummary sets the summary for an article.
func (s *Store) UpdateSummary(ctx context.Context, articleID int64, summary, model string) error {
	res, err := s.DB.ExecContext(ctx,
		`UPDATE articles SET summary = ?, summary_model = ? WHERE id = ?`,
		summary, nullable(model), articleID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// RequestSummary clears the 'deferred' marker on one article so the summary
// worker will pick it up on its next pass, reporting whether it actually
// changed anything.
//
// Deliberately narrow: only 'deferred' is cleared. Starring an article whose
// summary genuinely failed ('skipped') or whose feed is opted out ('excluded')
// must not quietly spend inference the reader didn't ask for — Resummarize is
// the explicit action for those.
//
// This is a convenience, not the gate: the on-demand poller gate consults
// ArticleSummaryRequested (whether the article is actually starred, saved, or
// pinned), not whether the marker has been cleared, so clearing it here only
// gets the article picked up promptly instead of waiting for the marker to be
// re-evaluated on the next tick — it is never load-bearing for whether the
// article gets summarized at all.
func (s *Store) RequestSummary(ctx context.Context, articleID int64) (bool, error) {
	res, err := s.DB.ExecContext(ctx,
		`UPDATE articles SET summary_model = NULL, summary = ''
		 WHERE id = ? AND summary_model = 'deferred'`, articleID)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// ArticleSummaryRequested reports whether ANY user has starred the article,
// saved it for later, or pinned it to a board whose summarize flag is set —
// i.e. whether a reader has actually asked for this article, as opposed to
// merely having a 'deferred' marker cleared.
//
// The on-demand poller gate (Task 12) consults THIS, not the marker, because
// the in-memory summary queue drops ids routinely under load — a dropped id
// would leave 'deferred' cleared with nobody re-enqueuing the article, and a
// marker-only gate would then never re-defer it, so the article would sit
// forever in a state that looks "requested" but isn't backed by any mark. Since
// the gate re-derives its answer from the marks on every pass instead, a
// dropped id just means the gate tries again next tick and gets the same
// (correct) answer.
//
// The board half requires summarize = 1 on the board: a board a user files
// things in rather than reads from (a link dump, an archive) must not trigger
// inference just because an article landed there.
func (s *Store) ArticleSummaryRequested(ctx context.Context, articleID int64) (bool, error) {
	var requested int
	err := s.reader().QueryRowContext(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM article_state
			WHERE article_id = ? AND (is_starred = 1 OR is_later = 1)
		) OR EXISTS (
			SELECT 1 FROM board_articles ba
			JOIN boards b ON b.id = ba.board_id
			WHERE ba.article_id = ? AND b.summarize = 1
		)`, articleID, articleID).Scan(&requested)
	if err != nil {
		return false, err
	}
	return requested != 0, nil
}

// UpdateCleanedHTML stores the LLM-produced ad-stripped article body.
func (s *Store) UpdateCleanedHTML(ctx context.Context, articleID int64, html string) error {
	_, err := s.DB.ExecContext(ctx,
		`UPDATE articles SET cleaned_html = ? WHERE id = ?`,
		html, articleID)
	return err
}

// UpdateArticleContent replaces the body fields after a re-extract pass. Used
// by the on-demand readability re-run that backs the reader pane's
// "Re-extract" button. cleaned_html is intentionally cleared — it was the
// ad-stripped projection of the OLD body, and stale cleaned_html shown over
// fresh content_text confuses both the UI and the summarizer.
func (s *Store) UpdateArticleContent(ctx context.Context, articleID int64, contentText, contentHTML, imageURL string) error {
	res, err := s.DB.ExecContext(ctx,
		`UPDATE articles SET content_text = ?, content_html = ?, image_url = ?, cleaned_html = '' WHERE id = ?`,
		contentText, contentHTML, imageURL, articleID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// Article-list paging bounds. Lists page 50 at a time via the keyset cursor
// ("Load more"); MaxArticleListLimit is the hard ceiling on a client-supplied
// ?limit=, protecting the correlated dup_count subquery from an unbounded
// fan-out.
const (
	defaultArticleListLimit = 50
	// MaxArticleListLimit caps a caller-requested page size. Exported so the
	// API handler clamps ?limit= to the same ceiling the store enforces.
	MaxArticleListLimit = 1000
)

// ListArticlesQuery parameterizes a user article list.
type ListArticlesQuery struct {
	View       string // today|fresh|unread|starred|later|shared (optional)
	FeedID     int64
	CategoryID int64
	BoardID    int64
	Unread     bool
	Starred    bool
	Later      bool
	FreshAfter int64 // unix seconds; if set, requires published_at >= this
	Limit      int
	// Keyset cursor: (publishedBefore, idBefore). Pass zero values for the
	// first page.
	PublishedBefore int64
	IDBefore        int64
	// SummaryGraceBefore bounds the summary gate: an article fetched before this
	// unix timestamp passes even if it has not been summarized yet. Zero keeps
	// the gate absolute (the old behaviour). Only consulted when
	// OnlySummarized is set.
	SummaryGraceBefore int64
	// OnlySummarized restricts results to articles the summarizer has already
	// processed (success or 'skipped' marker). The SPA passes true so users
	// never see a story before the LLM has had a chance to look at it.
	// Defaults to false — tests, admin tools, and the Fever shim get
	// everything by default.
	OnlySummarized bool
	// Tag filters to articles the user has tagged with this label (joined
	// against article_tags). Empty = no filter.
	Tag string
	// DedupUnread makes cross-feed dedup match suppressor siblings on is_read=0
	// even when the outer list itself isn't unread-filtered. Feed/category list
	// views show read+unread, but their sidebar badges count only unread; setting
	// this makes the list dedup unread copies the same way the badge does, so the
	// unread cards shown always equal the badge (no phantom count). The "unread"
	// and "fresh" views set it implicitly via buildArticleFilter.
	DedupUnread bool
	// FetchedFrom / FetchedBefore bound fetched_at to [FetchedFrom,
	// FetchedBefore) in unix seconds; zero leaves that side open. Applied in
	// SQL so the window is cut before LIMIT, not after. Used by the digest.
	FetchedFrom   int64
	FetchedBefore int64
}

// summaryProjection is the per-user view of the shared summary columns.
//
// A summary lives on the article row and is shared by every subscriber, but
// opting out of summaries is per-user (subscriptions.summarize, issue #163).
// So a user who opted out has the text blanked at serve time rather than the
// row being changed. summary_model is blanked with it — otherwise the API would
// report a model for a summary it isn't returning.
//
// Deliberately PARAMETERLESS: it goes in projection lists whose args are
// assembled positionally (see the userID prepend for dup_count in ListArticles),
// and a placeholder here would shift every following argument. It requires the
// subscriptions alias `s`, which every user-scoped article query joins.
const summaryProjection = `CASE WHEN s.summarize = 0 THEN '' ELSE IFNULL(a.summary,'') END, ` +
	`CASE WHEN s.summarize = 0 THEN '' ELSE IFNULL(a.summary_model,'') END`

// summaryGate returns the predicate deciding whether an article is visible
// under the AI-summary gate, for the given table alias, plus its args.
//
// The gate exists so a story isn't shown before the summarizer has looked at
// it. Left binary, that made visibility depend on LLM latency: on CPU-only
// inference an article could stay hidden for minutes, and one dropped from a
// full summary queue stayed hidden until the process restarted. graceBefore
// bounds it — an article fetched before that timestamp is shown regardless,
// so the gate holds in the common fast case and can never hide anything
// indefinitely.
//
// All three gate sites (list/count filter, the cross-feed dedup sibling
// subquery, and ListFeedsForUser) MUST use this. The sibling especially: if
// the suppressor's predicate doesn't match the rows being listed, a hidden
// lower-id copy suppresses its visible siblings and the count collapses to 0.
func summaryGate(alias string, graceBefore int64) (string, []any) {
	summarized := alias + ".summary_model IS NOT NULL AND " + alias + ".summary_model <> ''"
	if graceBefore <= 0 {
		return summarized, nil
	}
	return "(" + summarized + " OR " + alias + ".fetched_at < ?)", []any{graceBefore}
}

// buildArticleFilter assembles the FROM + WHERE clauses (and their args, in
// positional order) shared by ListArticles and CountArticles so a count can
// never diverge from the list it summarizes. It applies the view's read/star/
// later flags, feed/category/board/tag scope, the published-after window, the
// summary gate, the muted-feed exclusion, and cross-feed dedup. It does NOT
// apply keyset-cursor paging (list-only) — pass q.PublishedBefore/IDBefore for
// that via ListArticles.
func (s *Store) buildArticleFilter(userID int64, q ListArticlesQuery, withCursor bool) (from, where string, args []any) {
	var conds []string
	// Tags are stored normalized, so ?tag=AI must match the stored "ai".
	q.Tag = normalizeTag(q.Tag)

	// Source clause: shared-with-me uses a different join; other views all
	// scope to the user's subscriptions.
	from = `
FROM articles a
JOIN subscriptions s ON s.feed_id = a.feed_id AND s.user_id = ?
LEFT JOIN article_state st ON st.article_id = a.id AND st.user_id = ?`
	args = append(args, userID, userID)

	switch q.View {
	case "shared":
		// Shared articles are not scoped to a subscription — someone can share
		// a story from a feed the recipient doesn't follow. The subscriptions
		// join is still needed, LEFT and optional, because summaryProjection
		// reads `s.summarize`: a subscriber who opted out stays opted out here,
		// and a non-subscriber's NULL falls through to the summary being shown.
		// EXISTS rather than a JOIN on shares: shares has no unique constraint,
		// so the same article shared twice would otherwise list (and count) twice.
		from = `
FROM articles a
LEFT JOIN subscriptions s ON s.feed_id = a.feed_id AND s.user_id = ?
LEFT JOIN article_state st ON st.article_id = a.id AND st.user_id = ?`
		conds = append(conds, "EXISTS (SELECT 1 FROM shares sh WHERE sh.article_id = a.id AND sh.to_user = ?)")
		args = args[:0]
		args = append(args, userID, userID, userID)
	case "starred":
		q.Starred = true
	case "later":
		q.Later = true
	case "unread":
		q.Unread = true
		q.DedupUnread = true
	case "fresh":
		// Fresh = recent + unread, matching CountSmartViews.Fresh. Without
		// this, the list shows every article in the time window (read +
		// unread) while the sidebar badge counts only unread — users see
		// "Fresh 4" but click in and find 50 items.
		q.Unread = true
		q.DedupUnread = true
		// FreshAfter expected to be set by caller
	case "today":
		// caller can set FreshAfter to start-of-day
	}

	if q.FeedID > 0 {
		conds = append(conds, "a.feed_id = ?")
		args = append(args, q.FeedID)
	}
	if q.CategoryID > 0 {
		conds = append(conds, "s.category_id = ?")
		args = append(args, q.CategoryID)
	}
	if q.BoardID > 0 {
		from += `
JOIN board_articles ba ON ba.article_id = a.id
JOIN boards b ON b.id = ba.board_id AND b.user_id = ? AND b.id = ?`
		args = append(args, userID, q.BoardID)
	}
	if q.Tag != "" {
		from += `
JOIN article_tags atg ON atg.article_id = a.id AND atg.user_id = ? AND atg.tag = ?`
		args = append(args, userID, q.Tag)
	}
	// Unread MUST keep the IFNULL: an article with no article_state row has
	// never been interacted with, so a missing row means unread and has to be
	// coerced to 0. `st.is_read = 0` would silently drop every never-touched
	// article from every unread count and list.
	if q.Unread {
		conds = append(conds, "IFNULL(st.is_read,0) = 0")
	}
	// Starred/Later deliberately do NOT use IFNULL, even though the LEFT JOIN
	// can yield NULL. `NULL = 1` is NULL, so a missing state row is excluded
	// either way — the result set is identical. The bare form additionally lets
	// SQLite prove the predicate rejects NULLs, strength-reduce the LEFT JOIN
	// to an INNER JOIN, and drive the query from idx_state_user_star /
	// idx_state_user_later (a handful of rows) instead of scanning every
	// subscribed article and evaluating the dedup subquery on each. Measured on
	// 20k articles: 108ms -> 250us for the Starred badge. See
	// TestCountStarredLater_MatchesIFNULLSemantics.
	if q.Starred {
		conds = append(conds, "st.is_starred = 1")
	}
	if q.Later {
		conds = append(conds, "st.is_later = 1")
	}
	if q.FreshAfter > 0 {
		conds = append(conds, "IFNULL(a.published_at,0) >= ?")
		args = append(args, q.FreshAfter)
	}
	// Deliberately not mirrored into the dedup sibling below: a lower-id copy
	// fetched before the window was already eligible for an earlier digest,
	// so its later duplicate should stay suppressed rather than be re-sent.
	if q.FetchedFrom > 0 {
		conds = append(conds, "a.fetched_at >= ?")
		args = append(args, q.FetchedFrom)
	}
	if q.FetchedBefore > 0 {
		conds = append(conds, "a.fetched_at < ?")
		args = append(args, q.FetchedBefore)
	}
	if withCursor && (q.PublishedBefore > 0 || q.IDBefore > 0) {
		conds = append(conds, "(IFNULL(a.published_at,0) < ? OR (IFNULL(a.published_at,0) = ? AND a.id < ?))")
		args = append(args, q.PublishedBefore, q.PublishedBefore, q.IDBefore)
	}
	if q.OnlySummarized {
		gate, gateArgs := summaryGate("a", q.SummaryGraceBefore)
		conds = append(conds, gate)
		args = append(args, gateArgs...)
	}
	// Muted feeds: excluded from smart views (fresh/today/unread/starred/later)
	// and category views; still visible when the user explicitly clicks the
	// feed (FeedID > 0). The 'shared' view is also unaffected since it uses
	// a different join. Boards are explicit curation: muting a feed must not
	// pull an article off a board the user pinned it to.
	if q.View != "shared" && q.FeedID == 0 && q.BoardID == 0 {
		conds = append(conds, "s.muted = 0")
	}

	// Cross-feed dedup: when two feeds the user subscribes to publish the
	// same story, only the lowest-id copy wins. Two predicates OR'd:
	//   (a) same canonical cluster_id — exact URL after tracking-param
	//       stripping. Tightest match.
	//   (b) same title_fingerprint within a 48h window — catches wire
	//       stories republished by multiple outlets under different URLs.
	//       Window keeps headlines that happen to repeat across years
	//       ("Apple Q3 earnings") from collapsing across time.
	// Applied to feed/category/smart views alike (a duplicate story isn't
	// counted or shown anywhere twice); skipped only for shared (explicit
	// one-off share), board views (explicit curation), and tag views (an
	// explicit per-article label — the sibling isn't tag-filtered, so an
	// untagged lower-id copy would hide the tagged one). Empty cluster_id AND
	// empty title_fingerprint rows always pass (no signal in either dimension).
	//
	// The suppressor sibling (a3) must satisfy the SAME predicate — window,
	// summary gate, muted, and read/star/later — as the rows being listed.
	// Otherwise a lower-id copy the user can't see (already-read, out of window,
	// unsummarized) silently removes its visible copies, collapsing the count to
	// 0. Matching the predicate means a row is only deduped against a copy that
	// is actually present in the same view.
	if q.View != "shared" && q.BoardID == 0 && q.Tag == "" {
		var sib strings.Builder
		var sibArgs []any
		sib.WriteString(`
			SELECT 1 FROM articles a3
			JOIN subscriptions s3 ON s3.feed_id = a3.feed_id AND s3.user_id = ?`)
		sibArgs = append(sibArgs, userID)
		matchRead := q.Unread || q.DedupUnread
		if matchRead || q.Starred || q.Later {
			sib.WriteString(`
			LEFT JOIN article_state st3 ON st3.article_id = a3.id AND st3.user_id = ?`)
			sibArgs = append(sibArgs, userID)
		}
		sib.WriteString(`
			WHERE s3.muted = 0 AND a3.id < a.id`)
		if matchRead {
			sib.WriteString(" AND IFNULL(st3.is_read,0) = 0")
		}
		if q.Starred {
			sib.WriteString(" AND IFNULL(st3.is_starred,0) = 1")
		}
		if q.Later {
			sib.WriteString(" AND IFNULL(st3.is_later,0) = 1")
		}
		if q.FreshAfter > 0 {
			sib.WriteString(" AND IFNULL(a3.published_at,0) >= ?")
			sibArgs = append(sibArgs, q.FreshAfter)
		}
		if q.OnlySummarized {
			gate, gateArgs := summaryGate("a3", q.SummaryGraceBefore)
			sib.WriteString(" AND " + gate)
			sibArgs = append(sibArgs, gateArgs...)
		}
		sib.WriteString(`
			AND (
				(a3.cluster_id = a.cluster_id AND a3.cluster_id <> '')
				OR (
					a3.title_fingerprint = a.title_fingerprint
					AND a3.title_fingerprint <> ''
					AND ABS(IFNULL(a3.published_at,0) - IFNULL(a.published_at,0)) < 172800
				)
			)`)
		conds = append(conds, `(
			(IFNULL(a.cluster_id,'') = '' AND IFNULL(a.title_fingerprint,'') = '')
			OR NOT EXISTS (`+sib.String()+`
		))`)
		args = append(args, sibArgs...)
	}

	where = ""
	if len(conds) > 0 {
		where = "WHERE " + strings.Join(conds, " AND ")
	}
	return from, where, args
}

// ListArticles returns articles for the user under the given filters using
// keyset pagination on (published_at DESC, id DESC).
func (s *Store) ListArticles(ctx context.Context, userID int64, q ListArticlesQuery) ([]models.ArticleView, error) {
	if q.Limit <= 0 || q.Limit > MaxArticleListLimit {
		q.Limit = defaultArticleListLimit
	}

	from, where, args := s.buildArticleFilter(userID, q, true)

	// dup_count: when an article has a cluster_id, count how many OTHER
	// articles in the same cluster the user is subscribed to via different
	// feeds. The dedup filter above keeps the lowest-id row, so this count
	// tells the SPA "this article also appeared in N other feeds you follow"
	// and lets it render a pill.
	query := fmt.Sprintf(`
SELECT a.id, a.feed_id, a.guid, IFNULL(a.url,''), a.title, IFNULL(a.author,''),
       IFNULL(a.content_html,''), IFNULL(a.content_text,''), IFNULL(a.cleaned_html,''),
       `+summaryProjection+`,
       IFNULL(a.image_url,''), IFNULL(a.published_at,0),
       a.fetched_at, a.content_hash, IFNULL(a.tags,''),
       IFNULL(st.is_read,0), IFNULL(st.is_starred,0), IFNULL(st.is_later,0),
       CASE WHEN IFNULL(a.cluster_id,'') = '' AND IFNULL(a.title_fingerprint,'') = '' THEN 0 ELSE (
           SELECT COUNT(*) FROM articles a4
           JOIN subscriptions s4 ON s4.feed_id = a4.feed_id AND s4.user_id = ?
           WHERE s4.muted = 0 AND a4.id <> a.id AND (
               (a4.cluster_id = a.cluster_id AND a4.cluster_id <> '')
               OR (
                   a4.title_fingerprint = a.title_fingerprint
                   AND a4.title_fingerprint <> ''
                   AND ABS(IFNULL(a4.published_at,0) - IFNULL(a.published_at,0)) < 172800
               )
           )
       ) END AS dup_count
%s
%s
ORDER BY IFNULL(a.published_at,0) DESC, a.id DESC
LIMIT ?`, from, where)
	// dup_count parameter goes BEFORE the from/where args, so we have to
	// rebuild args carefully. Easier: prepend user id to args.
	args = append([]any{userID}, args...)
	args = append(args, q.Limit)

	rows, err := s.reader().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []models.ArticleView
	for rows.Next() {
		var v models.ArticleView
		var ir, is, il int
		if err := rows.Scan(&v.ID, &v.FeedID, &v.GUID, &v.URL, &v.Title, &v.Author,
			&v.ContentHTML, &v.ContentText, &v.CleanedHTML, &v.Summary, &v.SummaryModel,
			&v.ImageURL, &v.PublishedAt, &v.FetchedAt, &v.ContentHash, &v.Tags,
			&ir, &is, &il, &v.DupCount); err != nil {
			return nil, err
		}
		v.IsRead = ir == 1
		v.IsStarred = is == 1
		v.IsLater = il == 1
		out = append(out, v)
	}
	return out, rows.Err()
}

// CountArticles returns how many articles match the same filter ListArticles
// would return for q (ignoring keyset paging + limit). Sharing
// buildArticleFilter guarantees a badge can never disagree with the list it
// summarizes — the long-standing "sidebar says 9, column shows 6" bug came
// from count queries that omitted the summary gate and cross-feed dedup the
// list applied.
func (s *Store) CountArticles(ctx context.Context, userID int64, q ListArticlesQuery) (int, error) {
	from, where, args := s.buildArticleFilter(userID, q, false)
	var n int
	err := s.reader().QueryRowContext(ctx,
		fmt.Sprintf("SELECT COUNT(*)\n%s\n%s", from, where), args...).Scan(&n)
	return n, err
}

// CountUnread returns the user's unread count, optionally scoped to a feed or
// category. Pass 0 to skip a filter. Counts every article, including those
// not yet processed by the summarizer — use CountUnreadVisible for the
// user-facing badge that matches the list view.
func (s *Store) CountUnread(ctx context.Context, userID, feedID, categoryID int64) (int, error) {
	return s.countUnread(ctx, userID, feedID, categoryID, false)
}

// CountUnreadVisible is the same as CountUnread but only counts articles the
// summarizer has finished (success or 'skipped' marker). This is what drives
// the sidebar badges in the SPA.
func (s *Store) CountUnreadVisible(ctx context.Context, userID, feedID, categoryID int64) (int, error) {
	return s.countUnread(ctx, userID, feedID, categoryID, true)
}

func (s *Store) countUnread(ctx context.Context, userID, feedID, categoryID int64, onlySummarized bool) (int, error) {
	q := `
SELECT COUNT(*)
FROM articles a
JOIN subscriptions s ON s.feed_id = a.feed_id AND s.user_id = ?
LEFT JOIN article_state st ON st.article_id = a.id AND st.user_id = ?
WHERE IFNULL(st.is_read,0) = 0`
	args := []any{userID, userID}
	if onlySummarized {
		q += " AND a.summary_model IS NOT NULL AND a.summary_model <> ''"
	}
	// When scoped to a single feed the caller is asking for that feed
	// specifically (e.g., the sidebar feed-row badge); honor it even if muted.
	// For aggregate counts (across feeds), muted subscriptions don't count.
	if feedID > 0 {
		q += " AND a.feed_id = ?"
		args = append(args, feedID)
	} else {
		q += " AND s.muted = 0"
	}
	if categoryID > 0 {
		q += " AND s.category_id = ?"
		args = append(args, categoryID)
	}
	var n int
	err := s.DB.QueryRowContext(ctx, q, args...).Scan(&n)
	return n, err
}

// SmartViewCounts drives the sidebar badges for Fresh / Starred / Read Later /
// Shared. Each count uses the same semantics the corresponding list view
// shows, so the badge never lies relative to clicking through:
//   - Fresh: unread + summarized + published_at within the last 6 hours
//     (matches isFresh() in ArticleList.svelte; if that horizon ever moves
//     to a config value, update both at once).
//   - Starred: total starred articles.
//   - Later: total saved-for-later articles.
//   - Shared: count of unseen shares received (matches inbox/mention semantics).
type SmartViewCounts struct {
	Fresh   int `json:"fresh"`
	Starred int `json:"starred"`
	Later   int `json:"later"`
	Shared  int `json:"shared"`
	// Unread is the global "All Unread" badge: unread articles within the
	// user's unread window, deduped + gated identically to the All-Unread
	// list. UnreadByCategory is the same, scoped per category id, so a folder
	// badge matches the category list (cross-feed dedup means it can be less
	// than the sum of the per-feed badges inside it).
	Unread           int           `json:"unread"`
	UnreadByCategory map[int64]int `json:"unread_by_category"`
	// PendingSummary: articles in the user's subscribed feeds that the
	// summarizer hasn't touched yet (summary_model NULL or empty). Drains
	// as the poller's summary worker processes them. Drives the
	// "Summarizing N articles" indicator at the bottom of the sidebar.
	// Articles stamped 'disabled' or 'skipped' do NOT count — they've been
	// finalized one way or another.
	PendingSummary int `json:"pending_summary"`
}

// CountSmartViews returns all five counts in a single roundtrip. SQLite
// single-conn pool: bundling the queries doesn't help latency much, but it
// keeps the API surface small.
//
// freshWindow controls the Fresh-view cutoff (unread + summarized +
// published within the window). The caller passes cfg.FreshWindow so the
// EMBER_FRESH_WINDOW env var actually takes effect; a zero or negative
// window falls back to 6h to match the legacy hardcoded value.
func (s *Store) CountSmartViews(ctx context.Context, userID int64, freshWindow time.Duration, unreadCutoff int64, onlySummarized bool, summaryGraceBefore int64) (SmartViewCounts, error) {
	var c SmartViewCounts
	c.UnreadByCategory = map[int64]int{}
	if freshWindow <= 0 {
		freshWindow = 6 * time.Hour
	}
	// Fresh + All-Unread badges go through CountArticles so they share the exact
	// predicate (window, summary gate, cross-feed dedup) of the Fresh and
	// All-Unread lists — the badge can never disagree with the column.
	freshCutoff := s.nowUnix() - int64(freshWindow.Seconds())
	var err error
	if c.Fresh, err = s.CountArticles(ctx, userID, ListArticlesQuery{
		View: "fresh", FreshAfter: freshCutoff, OnlySummarized: onlySummarized, SummaryGraceBefore: summaryGraceBefore,
	}); err != nil {
		return c, fmt.Errorf("count fresh: %w", err)
	}
	if c.Unread, err = s.CountArticles(ctx, userID, ListArticlesQuery{
		View: "unread", FreshAfter: unreadCutoff, OnlySummarized: onlySummarized, SummaryGraceBefore: summaryGraceBefore,
	}); err != nil {
		return c, fmt.Errorf("count unread: %w", err)
	}
	// Per-category unread badges: ONE grouped query (not an N+1 per-category
	// fan-out on every smart-counts poll) that reuses the same predicate —
	// window, summary gate, cross-feed dedup — as the All-Unread list, so a
	// folder badge can never disagree with its column.
	if c.UnreadByCategory, err = s.CountUnreadByCategory(ctx, userID, ListArticlesQuery{
		FreshAfter: unreadCutoff, OnlySummarized: onlySummarized, SummaryGraceBefore: summaryGraceBefore,
	}); err != nil {
		return c, fmt.Errorf("count unread by category: %w", err)
	}
	// Starred + Read Later badges go through CountArticles (View=starred/later)
	// so they apply the SAME muted-exclusion, cross-feed dedup, and summary gate
	// as their lists. A raw COUNT(*) over article_state over-counts starred/saved
	// items that live in muted feeds, are duplicated across feeds, or whose
	// subscription is gone — making "Starred N" disagree with the column. No
	// window: the starred/later lists show items of any age (freshAfter unset).
	if c.Starred, err = s.CountArticles(ctx, userID, ListArticlesQuery{
		View: "starred", OnlySummarized: onlySummarized, SummaryGraceBefore: summaryGraceBefore,
	}); err != nil {
		return c, fmt.Errorf("count starred: %w", err)
	}
	if c.Later, err = s.CountArticles(ctx, userID, ListArticlesQuery{
		View: "later", OnlySummarized: onlySummarized, SummaryGraceBefore: summaryGraceBefore,
	}); err != nil {
		return c, fmt.Errorf("count later: %w", err)
	}
	if err := s.reader().QueryRowContext(ctx, `
SELECT COUNT(*) FROM shares WHERE to_user = ? AND seen = 0`,
		userID).Scan(&c.Shared); err != nil {
		return c, fmt.Errorf("count shared: %w", err)
	}
	// PendingSummary: scoped to the user's (non-muted) feeds. Muted feeds
	// are excluded because the user has signalled they don't care; their
	// pending count would just inflate the indicator with no signal.
	if err := s.reader().QueryRowContext(ctx, `
SELECT COUNT(*)
FROM articles a
JOIN subscriptions sub ON sub.feed_id = a.feed_id AND sub.user_id = ?
WHERE sub.muted = 0
  AND sub.summarize = 1
  AND (a.summary_model IS NULL OR a.summary_model = '')`,
		userID).Scan(&c.PendingSummary); err != nil {
		return c, fmt.Errorf("count pending summary: %w", err)
	}
	return c, nil
}

// CountUnreadByCategory returns unread counts keyed by category id in a SINGLE
// grouped query. It reuses buildArticleFilter so the predicate (window, summary
// gate, cross-feed dedup, muted handling) is byte-for-byte the one the article
// list + CountArticles apply — a folder badge can never diverge from its
// column. Only categories with at least one matching article appear in the map
// (the SPA treats a missing key as zero). q.Unread is forced on; pass
// FreshAfter / OnlySummarized to scope the window + summary gate.
func (s *Store) CountUnreadByCategory(ctx context.Context, userID int64, q ListArticlesQuery) (map[int64]int, error) {
	q.Unread = true
	from, where, args := s.buildArticleFilter(userID, q, false)
	if where == "" {
		where = "WHERE s.category_id IS NOT NULL"
	} else {
		where += " AND s.category_id IS NOT NULL"
	}
	rows, err := s.reader().QueryContext(ctx,
		fmt.Sprintf("SELECT s.category_id, COUNT(*)\n%s\n%s\nGROUP BY s.category_id", from, where), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]int{}
	for rows.Next() {
		var cid int64
		var n int
		if err := rows.Scan(&cid, &n); err != nil {
			return nil, err
		}
		out[cid] = n
	}
	return out, rows.Err()
}

// CountUnreadByFeed returns deduped unread counts keyed by feed id in a SINGLE
// grouped query. Like CountUnreadByCategory it reuses buildArticleFilter so the
// cross-feed dedup (a duplicate story is owned by its lowest-id feed) and the
// window/summary-gate/muted predicate are byte-for-byte the ones the SPA feed
// list applies — a per-feed badge can never exceed its column, and the deduped
// per-feed badges sum to the All-Unread badge. Only feeds with at least one
// matching article appear in the map (the SPA treats a missing key as zero).
// Pass FreshAfter / OnlySummarized to scope the window + summary gate.
func (s *Store) CountUnreadByFeed(ctx context.Context, userID int64, q ListArticlesQuery) (map[int64]int, error) {
	q.Unread = true
	from, where, args := s.buildArticleFilter(userID, q, false)
	rows, err := s.reader().QueryContext(ctx,
		fmt.Sprintf("SELECT a.feed_id, COUNT(*)\n%s\n%s\nGROUP BY a.feed_id", from, where), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]int{}
	for rows.Next() {
		var fid int64
		var n int
		if err := rows.Scan(&fid, &n); err != nil {
			return nil, err
		}
		out[fid] = n
	}
	return out, rows.Err()
}

func scanArticle(row scannable) (models.Article, error) {
	var a models.Article
	err := row.Scan(&a.ID, &a.FeedID, &a.GUID, &a.URL, &a.Title, &a.Author,
		&a.ContentHTML, &a.ContentText, &a.CleanedHTML, &a.Summary, &a.SummaryModel,
		&a.ImageURL, &a.PublishedAt, &a.FetchedAt, &a.ContentHash, &a.Tags)
	if errors.Is(err, sql.ErrNoRows) {
		return models.Article{}, ErrNotFound
	}
	return a, err
}

// ClusterSibling is a peer of the requested article: same cluster_id,
// reachable via a different subscription owned by the same user.
type ClusterSibling struct {
	ArticleID int64  `json:"article_id"`
	FeedID    int64  `json:"feed_id"`
	FeedTitle string `json:"feed_title"`
	URL       string `json:"url"`
	IsRead    bool   `json:"is_read"`
	IsStarred bool   `json:"is_starred"`
}

// ListClusterSiblings returns the other articles in the same cluster as the
// given article that the user is subscribed to via different feeds. Two
// match criteria (OR'd): same cluster_id (canonical URL), or same
// title_fingerprint within a 48h published_at window (catches syndicated
// wire stories under different URLs). The requested article itself is
// excluded. Order is feed title asc for stable UI. Returns an empty slice
// (no error) when the article has neither a cluster_id nor a fingerprint —
// the caller's "Also in N feeds" pill won't have been shown anyway.
//
// Returns ErrNotFound when the article doesn't exist or the user can't see
// it (no subscription to its feed, or the feed is muted).
func (s *Store) ListClusterSiblings(ctx context.Context, userID, articleID int64) ([]ClusterSibling, error) {
	// Grab the article's cluster_id, title_fingerprint, and published_at —
	// the three inputs the sibling query needs.
	var cid, fp string
	var pubAt int64
	err := s.reader().QueryRowContext(ctx, `
		SELECT IFNULL(a.cluster_id,''), IFNULL(a.title_fingerprint,''), IFNULL(a.published_at,0)
		FROM articles a
		JOIN subscriptions sub ON sub.feed_id = a.feed_id AND sub.user_id = ? AND sub.muted = 0
		WHERE a.id = ?`, userID, articleID).Scan(&cid, &fp, &pubAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("list cluster siblings: lookup: %w", err)
	}
	if cid == "" && fp == "" {
		return []ClusterSibling{}, nil
	}

	rows, err := s.reader().QueryContext(ctx, `
		SELECT a.id, a.feed_id, IFNULL(f.title,''), IFNULL(a.url,''),
		       IFNULL(st.is_read,0), IFNULL(st.is_starred,0)
		FROM articles a
		JOIN feeds f ON f.id = a.feed_id
		JOIN subscriptions sub ON sub.feed_id = a.feed_id AND sub.user_id = ? AND sub.muted = 0
		LEFT JOIN article_state st ON st.article_id = a.id AND st.user_id = ?
		WHERE a.id <> ? AND (
			(a.cluster_id = ? AND a.cluster_id <> '')
			OR (
				a.title_fingerprint = ? AND a.title_fingerprint <> ''
				AND ABS(IFNULL(a.published_at,0) - ?) < 172800
			)
		)
		ORDER BY f.title ASC, a.id ASC`,
		userID, userID, articleID, cid, fp, pubAt)
	if err != nil {
		return nil, fmt.Errorf("list cluster siblings: query: %w", err)
	}
	defer rows.Close()

	var out []ClusterSibling
	for rows.Next() {
		var s ClusterSibling
		var ir, is int
		if err := rows.Scan(&s.ArticleID, &s.FeedID, &s.FeedTitle, &s.URL, &ir, &is); err != nil {
			return nil, fmt.Errorf("list cluster siblings: scan: %w", err)
		}
		s.IsRead = ir != 0
		s.IsStarred = is != 0
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list cluster siblings: iterate: %w", err)
	}
	if out == nil {
		out = []ClusterSibling{}
	}
	return out, nil
}
