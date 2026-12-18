package poller

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/net/html"

	"github.com/brandonhon/ember/internal/feed"
	"github.com/brandonhon/ember/internal/filters"
	"github.com/brandonhon/ember/internal/models"
	"github.com/brandonhon/ember/internal/store"
	"github.com/brandonhon/ember/internal/summarize"
	"github.com/brandonhon/ember/internal/urlcheck"
)

// Fetcher is the subset of *feed.Fetcher the poller depends on. Defined
// locally so tests can inject a fake.
type Fetcher interface {
	Fetch(ctx context.Context, url, etag, lastModified string) (feed.FetchResult, error)
}

// Config controls poller runtime.
type Config struct {
	Tick          time.Duration
	Concurrency   int
	SummaryQueue  int
	BatchLimit    int
	Now           func() time.Time
	SummaryWorker bool // if false, no async summary worker (tests)
	// EnrichOnIngest controls whether anemic article bodies trigger a
	// readability HTTP fetch against the article URL. Default true in
	// production; tests set false to keep them fast.
	EnrichOnIngest bool
	// DisableImages drops image_url at ingest so the article hero image is
	// never stored. Set via EMBER_DISABLE_IMAGES at install.
	DisableImages bool
	// AllowPrivateURLs disables the SSRF block on outbound fetches.
	AllowPrivateURLs bool
	// InitialBacklogHoursFallback is the env-derived default for the first-
	// ingest backlog window applied when a feed is fetched for the very first
	// time (f.LastFetched == 0). The poller resolves the live value by
	// preferring the app_settings row over this fallback. Set 0 to disable
	// the gate (ingest the feed's full upstream history).
	InitialBacklogHoursFallback int
	// MinIntervalFallback is the env-derived floor for the adaptive fetch
	// interval (EMBER_POLL_MIN_INTERVAL, default store.DefaultPollMinInterval).
	// The poller resolves the live value by preferring the app_settings row
	// over this fallback, so admin changes apply on the next fetch without a
	// restart.
	MinIntervalFallback time.Duration
	// SummaryTimeoutSecondsFallback is the env-derived default
	// (EMBER_SUMMARY_TIMEOUT_SECONDS) for how long one summarization request may
	// run. The poller resolves the live value by preferring the app_settings row
	// over this fallback, so an admin's change applies to the next article
	// without a restart.
	SummaryTimeoutSecondsFallback int
	// SummariesEnabledFallback is the env-derived default (the negation of
	// EMBER_DISABLE_SUMMARIES) for the summaries_enabled setting. The poller
	// resolves the live value per article so an admin's toggle applies without
	// a restart.
	SummariesEnabledFallback bool
	// SummarizeModeFallback is the env-derived default for the server-wide
	// summarize mode (store.ModeAll or store.ModeOnDemand). The poller
	// resolves the live value by preferring the app_settings row over this
	// fallback, so an admin's change applies to the next article without a
	// restart.
	SummarizeModeFallback string
	// SummarizerReady reports whether the wired summarizer can actually answer
	// right now. Nil means "always ready", which is what tests and any caller
	// passing a concrete backend want.
	//
	// It exists because the Switcher made p.Summarizer permanently non-nil in
	// production: the nil-Summarizer branches below can no longer fire, so an
	// admin who selects a hosted backend and has not yet pasted the API key
	// would have every incoming article handed to a backend that errors — and
	// summarizeOne's failure path stamps 'skipped', which is terminal and only
	// undone by a manual Resummarize. With this hook the same articles are
	// stamped 'disabled' instead, which the Requeue action reverses in one
	// click once the key is in place.
	SummarizerReady func() bool
}

// effectiveBounds resolves the live adaptive-interval floor (admin-set in
// app_settings, overlaying the env fallback, clamped to the hard safety
// range) and the matching ceiling (MaxInterval, raised to the floor if a high
// floor would otherwise exceed it).
func (p *Poller) effectiveBounds(ctx context.Context) (minIv, maxIv time.Duration) {
	minIv = p.Store.ResolvePollMinInterval(ctx, p.Config.MinIntervalFallback)
	maxIv = MaxInterval
	if minIv > maxIv {
		maxIv = minIv
	}
	return minIv, maxIv
}

// summariesEnabled resolves the live on/off switch (admin-set in app_settings,
// overlaying the env fallback) AND whether the selected backend is actually
// configured. The two are one gate for the poller's purposes: an unconfigured
// backend and a switched-off one are equally unable to produce a summary, and
// both want the pending row finalized as 'disabled' rather than left invisible
// behind the summary gate.
func (p *Poller) summariesEnabled(ctx context.Context) bool {
	if p.Config.SummarizerReady != nil && !p.Config.SummarizerReady() {
		return false
	}
	return p.Store.ResolveSummariesEnabled(ctx, p.Config.SummariesEnabledFallback)
}

// Metrics is an in-memory snapshot for observability/tests.
type Metrics struct {
	TicksTotal       atomic.Int64
	FetchesTotal     atomic.Int64
	FetchesErrored   atomic.Int64
	NewArticlesTotal atomic.Int64
	SummariesTotal   atomic.Int64
	SummariesErrored atomic.Int64
}

// Poller drives feed fetching.
type Poller struct {
	Store      *store.Store
	Fetcher    Fetcher
	Summarizer summarize.Summarizer
	Logger     *slog.Logger
	Config     Config
	Metrics    *Metrics

	summaryCh chan int64 // article IDs awaiting summary
}

// New constructs a Poller.
func New(st *store.Store, f Fetcher, s summarize.Summarizer, cfg Config, lg *slog.Logger) *Poller {
	if cfg.Tick <= 0 {
		cfg.Tick = 60 * time.Second
	}
	if cfg.Concurrency <= 0 {
		cfg.Concurrency = 8
	}
	if cfg.SummaryQueue <= 0 {
		cfg.SummaryQueue = 256
	}
	if cfg.BatchLimit <= 0 {
		cfg.BatchLimit = 50
	}
	if cfg.SummaryTimeoutSecondsFallback <= 0 {
		cfg.SummaryTimeoutSecondsFallback = store.DefaultSummaryTimeoutSeconds
	}
	if cfg.SummarizeModeFallback == "" {
		cfg.SummarizeModeFallback = store.ModeAll
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if lg == nil {
		lg = slog.Default()
	}
	return &Poller{
		Store:      st,
		Fetcher:    f,
		Summarizer: s,
		Logger:     lg,
		Config:     cfg,
		Metrics:    &Metrics{},
		summaryCh:  make(chan int64, cfg.SummaryQueue),
	}
}

// Run starts the poller scheduler and worker pool. Returns when ctx is done.
func (p *Poller) Run(ctx context.Context) {
	var wg sync.WaitGroup

	if p.Config.SummaryWorker && p.Summarizer != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p.summaryWorker(ctx)
		}()
		// Backfill: enqueue any article that doesn't yet have a summary so a
		// restart picks up where the previous process left off. Runs once at
		// startup; the channel buffer caps how many we queue eagerly. Tracked
		// in the same WaitGroup so a shutdown-time send on summaryCh can't
		// race with the channel being closed.
		wg.Add(1)
		go func() {
			defer wg.Done()
			p.enqueuePendingSummaries(ctx)
		}()
	}

	// Same idea with no summarizer wired up at all (nil Summarizer — tests, and
	// any build that constructs the poller without one): ingest stamps each new
	// article 'disabled' (see fetchAndStore), but that write shares the poll
	// context, so a shutdown landing between the INSERT and the stamp strands
	// the row at NULL — where it counts toward pending_summary forever with no
	// worker to drain it. Heal the backlog once at startup.
	//
	// A summarizer that exists but is switched off at runtime is NOT this case:
	// enqueuePendingSummaries drains that backlog on every tick, which also
	// covers the boot pass because Run calls it above.
	if p.Summarizer == nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p.stampPendingDisabled(ctx)
		}()
	}

	ticker := time.NewTicker(p.Config.Tick)
	defer ticker.Stop()

	// Tick once immediately.
	p.Tick(ctx)
	for {
		select {
		case <-ctx.Done():
			// Don't close summaryCh: request handlers (RefreshFeed,
			// handleAddFeed) may still call EnqueueSummary during the HTTP
			// graceful-shutdown window, and a send on a closed channel
			// panics regardless of any default case. summaryWorker exits on
			// ctx.Done() — closing the channel was redundant.
			wg.Wait()
			return
		case <-ticker.C:
			p.Tick(ctx)
			// Re-enqueue anything still unsummarized. EnqueueSummary is
			// best-effort and silently drops when the queue is full, which
			// on slow inference happens routinely; before this ran on every
			// tick, a dropped article kept summary_model empty and stayed
			// hidden behind the summary gate until the process restarted,
			// because the backfill was startup-only. Cheap: one LIMITed
			// query, and it returns immediately when nothing is pending.
			if p.Summarizer != nil {
				p.enqueuePendingSummaries(ctx)
			}
		}
	}
}

// Tick runs one scheduling pass. Selects due feeds and dispatches them on the
// worker pool, waits for them to complete.
func (p *Poller) Tick(ctx context.Context) {
	p.Metrics.TicksTotal.Add(1)
	cutoff := p.Config.Now().Unix()
	due, err := p.Store.FeedsDue(ctx, cutoff, p.Config.BatchLimit)
	if err != nil {
		p.Logger.Error("poller: feeds due query failed", "err", err)
		return
	}
	if len(due) == 0 {
		return
	}
	jobs := make(chan models.Feed, len(due))
	var wg sync.WaitGroup
	for range p.Config.Concurrency {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for f := range jobs {
				p.fetchAndStore(ctx, f)
			}
		}()
	}
	for _, f := range due {
		jobs <- f
	}
	close(jobs)
	wg.Wait()
}

// MetricsSnapshot returns a copy of the poller's atomic counters keyed by
// snake-case names suitable for emission as Prometheus metrics.
func (p *Poller) MetricsSnapshot() map[string]int64 {
	return map[string]int64{
		"ticks_total":         p.Metrics.TicksTotal.Load(),
		"fetches_total":       p.Metrics.FetchesTotal.Load(),
		"fetches_errored":     p.Metrics.FetchesErrored.Load(),
		"new_articles_total":  p.Metrics.NewArticlesTotal.Load(),
		"summaries_total":     p.Metrics.SummariesTotal.Load(),
		"summaries_errored":   p.Metrics.SummariesErrored.Load(),
		"summary_queue_depth": int64(len(p.summaryCh)),
	}
}

// EnqueueSummary best-effort places an article id on the summary queue.
// Returns true if the id was enqueued, false if the queue is full or no
// summarizer is configured.
func (p *Poller) EnqueueSummary(articleID int64) bool {
	if p.Summarizer == nil {
		return false
	}
	select {
	case p.summaryCh <- articleID:
		return true
	default:
		return false
	}
}

// ExtractArticle re-runs the readability extractor against the article's URL
// and overwrites content_text + content_html when extraction yields more
// text. Backs the "Re-extract" button in the reader pane — for feeds whose
// excerpts slipped past shouldEnrich at ingest time. Returns store.ErrNotFound
// when the article doesn't exist; store.ErrNoNewContent when readability ran
// but produced no improvement over what's already stored (the handler maps
// that to a 200 with status=no_change).
func (p *Poller) ExtractArticle(ctx context.Context, articleID int64) error {
	a, err := p.Store.GetArticle(ctx, articleID)
	if err != nil {
		return err
	}
	if a.URL == "" {
		return errors.New("article has no URL to extract from")
	}
	before := strings.TrimSpace(a.ContentText)
	p.enrichWithReadability(ctx, &a)
	after := strings.TrimSpace(a.ContentText)
	if after == before {
		// enrichWithReadability already bails when readability returns less
		// text than we had. Same-length / same-content means nothing to write.
		return store.ErrNoNewContent
	}
	return p.Store.UpdateArticleContent(ctx, articleID, a.ContentText, a.ContentHTML, a.ImageURL)
}

// RefreshFeed forces an immediate fetch of a single feed.
func (p *Poller) RefreshFeed(ctx context.Context, feedID int64) error {
	f, err := p.Store.GetFeed(ctx, feedID)
	if err != nil {
		return err
	}
	p.fetchAndStore(ctx, f)
	return nil
}

func (p *Poller) fetchAndStore(ctx context.Context, f models.Feed) {
	// Synthetic feeds (email-inbox://, ttrss-import://) have nothing to fetch.
	// FeedsDue already skips them, but RefreshFeed does not go through it, and
	// recording a failure here would also un-park a parked import feed.
	if u := strings.ToLower(f.URL); !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
		return
	}
	p.Metrics.FetchesTotal.Add(1)
	res, err := p.Fetcher.Fetch(ctx, f.URL, f.ETag, f.LastModified)
	now := p.Config.Now()
	minIv, maxIv := p.effectiveBounds(ctx)
	if err != nil {
		p.recordFetchFailure(ctx, f, now, minIv, maxIv, err)
		p.Logger.Warn("poller: fetch failed", "feed_id", f.ID, "url", f.URL, "err", err)
		return
	}

	// 304 — nothing new.
	if !res.Changed {
		iv := AdaptiveInterval(IntervalInputs{
			NewArticles: 0,
			Current:     time.Duration(f.FetchInterval) * time.Second,
		}, minIv, maxIv)
		_ = p.Store.UpdateFeedFetch(ctx, f.ID, store.UpdateFeedFetchPatch{
			LastFetched: now.Unix(),
			NextFetch:   now.Add(iv).Unix(),
			ErrorCount:  0,
			// Persisted so the next computation starts from it; without this
			// every feed stays at its creation-time interval.
			FetchInterval: int64(iv / time.Second),
		})
		return
	}

	parsed, err := feed.Parse(ctx, f.ID, res.Body, f.URL)
	if err != nil {
		// Same treatment as a fetch failure: a feed that can't be parsed is
		// broken, and re-requesting it at the floor interval forever just
		// hammers someone else's origin.
		p.recordFetchFailure(ctx, f, now, minIv, maxIv, err)
		p.Logger.Warn("poller: parse failed", "feed_id", f.ID, "err", err)
		return
	}

	// Resolve subscribers once per feed; reused for filter application below.
	subs, subErr := p.Store.ListSubscriberIDs(ctx, f.ID)
	if subErr != nil {
		p.Logger.Warn("poller: list subscribers", "feed_id", f.ID, "err", subErr)
	}

	// Initial-backlog gate: on a feed's first-ever ingest drop entries
	// published more than N hours ago so adding a long-lived feed doesn't dump
	// months of history into the reader. Subsequent polls of the same feed
	// never apply the gate. Articles missing published_at are kept (a feed
	// that doesn't date its entries is more often "new dropped on us" than
	// "ancient archive"). 0 hours disables the gate entirely.
	//
	// "First ingest" can't be LastFetched == 0 alone: recordFetchFailure
	// stamps last_fetched too, so a new feed whose first fetch failed would
	// skip the gate. Having no stored articles is the success-only signal.
	firstIngest := f.LastFetched == 0
	if !firstIngest {
		has, err := p.Store.FeedHasArticles(ctx, f.ID)
		if err != nil {
			p.Logger.Warn("poller: check feed has articles", "feed_id", f.ID, "err", err)
		}
		firstIngest = err == nil && !has
	}
	var backlogCutoff int64
	if firstIngest {
		hours := p.Store.ResolveBacklogHours(ctx, p.Config.InitialBacklogHoursFallback)
		if hours > 0 {
			backlogCutoff = now.Add(-time.Duration(hours) * time.Hour).Unix()
		}
	}

	// Entries past the retention window would be deleted by the next daily
	// PruneArticles sweep (same RetentionHours cutoff). Re-inserting them each
	// poll only to prune them again re-runs filters and summaries and resets
	// read state, so skip them on every poll, not just the first.
	retentionCutoff := now.Add(-time.Duration(store.RetentionHours) * time.Hour).Unix()

	var newCount int
	for _, a := range parsed.Articles {
		if backlogCutoff > 0 && a.PublishedAt > 0 && a.PublishedAt < backlogCutoff {
			continue
		}
		if a.PublishedAt > 0 && a.PublishedAt < retentionCutoff {
			continue
		}
		// If the feed's body is just a link list (HN-style) or too short to
		// be useful, fetch readability against the article URL to extract real
		// content + a lead image. Best-effort: never blocks ingest on failure.
		if p.Config.EnrichOnIngest && p.shouldEnrich(a) {
			p.enrichWithReadability(ctx, &a)
		}
		// Strip aggregator residue ("Comments", "View Comments", "Read more")
		// no matter how the body got here. Even after enrichment some sites
		// leave a standalone <p>Comments</p> trailing the article.
		if before := a.ContentHTML; before != "" {
			a.ContentHTML = stripCommentsResidue(before)
			// Curated per-publisher in-body ad removal (no-op for unvetted hosts).
			a.ContentHTML = feed.StripPublisherAds(a.ContentHTML, a.URL)
		}
		if p.Config.DisableImages {
			a.ImageURL = ""
		}
		stored, inserted, err := p.Store.UpsertArticle(ctx, a)
		if err != nil {
			p.Logger.Warn("poller: upsert article failed", "feed_id", f.ID, "guid", a.GUID, "err", err)
			continue
		}
		if !inserted {
			continue
		}
		newCount++
		// Apply each subscriber's filters to the new article.
		for _, userID := range subs {
			p.applyFiltersForUser(ctx, userID, stored)
		}
		// Enqueue for summarization (best-effort; drop if queue full). With no
		// summarizer wired up at all we stamp summary_model='disabled' here
		// instead, so the SPA's OnlySummarized filter passes the article
		// through — otherwise new articles would never appear without a manual
		// refresh. Note this branch is about a nil Summarizer, not about the
		// runtime summaries_enabled switch: that one is decided at the consumer
		// (summarizeOne), which is the only place that sees every enqueue path.
		if p.Summarizer != nil {
			// Best-effort; EnqueueSummary drops the id when the queue is full.
			p.EnqueueSummary(stored.ID)
		} else {
			if err := p.Store.UpdateSummary(ctx, stored.ID, "", "disabled"); err != nil {
				p.Logger.Warn("poller: stamp summary_model=disabled", "article_id", stored.ID, "err", err)
			}
		}
	}
	p.Metrics.NewArticlesTotal.Add(int64(newCount))

	iv := AdaptiveInterval(IntervalInputs{
		NewArticles: newCount,
		Current:     time.Duration(f.FetchInterval) * time.Second,
	}, minIv, maxIv)
	// Title/site_url enrichment on first successful fetch.
	patch := store.UpdateFeedFetchPatch{
		LastFetched:   now.Unix(),
		NextFetch:     now.Add(iv).Unix(),
		ErrorCount:    0,
		FetchInterval: int64(iv / time.Second),
	}
	if res.ETag != "" {
		patch.ETag = ptr(res.ETag)
	}
	if res.LastModified != "" {
		patch.LastModified = ptr(res.LastModified)
	}
	if parsed.Title != "" && f.Title != parsed.Title {
		patch.Title = ptr(parsed.Title)
	}
	if parsed.SiteURL != "" {
		patch.SiteURL = ptr(parsed.SiteURL)
	}
	_ = p.Store.UpdateFeedFetch(ctx, f.ID, patch)
}

// recordFetchFailure counts the error, widens the retry interval, and records
// the cause. Fetch failures and parse failures are deliberately identical:
// both increment error_count, so both must back off exponentially. Treating
// only one of them adaptively meant a permanently-malformed feed was
// re-requested at the floor interval indefinitely.
func (p *Poller) recordFetchFailure(ctx context.Context, f models.Feed, now time.Time, minIv, maxIv time.Duration, cause error) {
	p.Metrics.FetchesErrored.Add(1)
	errCount := f.ErrorCount + 1
	next := now.Add(AdaptiveInterval(IntervalInputs{
		HadError: true, ErrorCount: errCount,
		Current: time.Duration(f.FetchInterval) * time.Second,
	}, minIv, maxIv))
	// FetchInterval is deliberately left unset: the backoff above is derived
	// from the stored base shifted by errCount, so persisting the shifted
	// value would compound it and strand a recovered feed at the ceiling.
	_ = p.Store.UpdateFeedFetch(ctx, f.ID, store.UpdateFeedFetchPatch{
		LastFetched: now.Unix(),
		NextFetch:   next.Unix(),
		ErrorCount:  errCount,
		// Sanitized: feeds.last_error is read by every subscriber of the feed
		// via GET /api/feeds, and a raw transport error embeds resolved
		// addresses. Both call sites log the unmodified error for operators.
		LastError: publicFetchError(cause),
	})
}

// linkListRE matches "Article URL: ... Comments URL: ..." — the canonical
// HN-style RSS body that has no actual article text in it.
var linkListRE = regexp.MustCompile(`(?i)\bcomments\s*url\b|^article\s*url\b`)

// aggregatorHosts are link-aggregator sites whose RSS entries don't contain
// the actual article body. When the article URL points to one of these and
// readability fails to extract anything substantial, we fall back to the
// first external link found in the original feed body.
var aggregatorHosts = map[string]bool{
	"lobste.rs":            true,
	"news.ycombinator.com": true,
	"reddit.com":           true,
	"old.reddit.com":       true,
	"www.reddit.com":       true,
	"hckrnews.com":         true,
	"feedproxy.google.com": true,
}

// commentsResidueInner is the inner content pattern for "comments only"
// snippets — text that is just "Comments", "View Comments", "Read more",
// etc., optionally wrapped in nested tags (like <a>Comments</a>).
const commentsResidueInner = `\s*(?:<[^>]+>\s*)*(?:View\s+)?(?:Read\s+more|Read\s+the\s+rest|Comments?(?:\s*\(\d+\))?|Continue\s+reading|Discuss(?:\s+on\s+\w+)?|See\s+comments)\s*(?:<[^>]+>\s*)*`

// commentsResidueREs are per-tag matchers. Go's RE2 has no backreferences,
// so we can't use `<(p|li|div)>...</\1>`. Instead we apply a regex per tag.
var commentsResidueREs = []*regexp.Regexp{
	regexp.MustCompile(`(?is)<p[^>]*>` + commentsResidueInner + `</p>`),
	regexp.MustCompile(`(?is)<li[^>]*>` + commentsResidueInner + `</li>`),
	regexp.MustCompile(`(?is)<div[^>]*>` + commentsResidueInner + `</div>`),
}

// stripCommentsResidue removes stand-alone "Comments"/"Read more" paragraphs
// from an article HTML body. Safe to run on any content_html: real article
// paragraphs are too long to match the pattern.
func stripCommentsResidue(html string) string {
	for _, re := range commentsResidueREs {
		html = re.ReplaceAllString(html, "")
	}
	return html
}

// hostOf returns the lowercased hostname of a URL, or "" if it can't be parsed.
func hostOf(u string) string {
	if u == "" {
		return ""
	}
	parsed, err := url.Parse(u)
	if err != nil {
		return ""
	}
	return strings.ToLower(parsed.Host)
}

// firstExternalLink scans HTML for the first <a href="..."> whose host is not
// one of the aggregator hosts and not the source host. Uses the
// golang.org/x/net/html tokenizer so single-quoted, unquoted, and
// case-varied attribute forms are handled correctly — regex-based parsing was
// bypassable via attribute quoting tricks.
func firstExternalLink(body, sourceURL string) string {
	srcHost := hostOf(sourceURL)
	tok := html.NewTokenizer(strings.NewReader(body))
	for {
		tt := tok.Next()
		if tt == html.ErrorToken {
			break
		}
		if tt != html.StartTagToken && tt != html.SelfClosingTagToken {
			continue
		}
		t := tok.Token()
		if t.Data != "a" {
			continue
		}
		for _, attr := range t.Attr {
			if !strings.EqualFold(attr.Key, "href") {
				continue
			}
			candidate := attr.Val
			host := hostOf(candidate)
			if host == "" || host == srcHost {
				break
			}
			if aggregatorHosts[host] {
				break
			}
			if !strings.HasPrefix(candidate, "http") {
				break
			}
			return candidate
		}
	}
	return ""
}

// shouldEnrich returns true when the article's parsed body is too thin or
// looks like a link list — readability against the article URL will usually
// produce something more useful.
//
// Threshold history: original gate was <200, bumped to <400 in PR #48 after
// TheHackerNews / Feedburner excerpts slipped through, then to <600 (this
// change) after a live test confirmed a 396-char excerpt was *just* under
// the previous gate. 600 keeps us safely below where linkListRE takes over
// at <800. enrichWithReadability already bails when readability returns
// less text than we have, so a wrong-positive only costs one HTTP round-trip
// per first-ingest.
func (p *Poller) shouldEnrich(a models.Article) bool {
	if a.URL == "" {
		return false
	}
	text := strings.TrimSpace(a.ContentText)
	if len(text) < 600 {
		return true
	}
	if linkListRE.MatchString(text) && len(text) < 800 {
		return true
	}
	return false
}

// enrichWithReadability fetches the article URL through go-readability and
// replaces the parsed body + image_url with the extracted content. When the
// article URL points to a link aggregator (Lobsters, HN, Reddit), we first
// look for an external link in the feed body and use that instead — the
// aggregator page's "real" content is comments, which isn't what we want.
//
// Failures are logged and the original article is left intact. Re-computes
// the content_hash so dedup works on the enriched body for new articles.
func (p *Poller) enrichWithReadability(ctx context.Context, a *models.Article) {
	target := a.URL
	if aggregatorHosts[hostOf(target)] {
		if ext := firstExternalLink(a.ContentHTML, a.URL); ext != "" {
			target = ext
		} else {
			// Aggregator page with no extractable external link — readability
			// would just re-fetch comments. Skip.
			p.Logger.Debug("poller: aggregator article with no external link, skipping enrich", "url", a.URL)
			return
		}
	}
	// Short per-request timeout so a slow site doesn't stall the whole feed.
	rctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	// SSRF check: the target may have come from a feed body (aggregator path)
	// and could be any URL the publisher chose.
	if err := urlcheck.Check(rctx, target, p.Config.AllowPrivateURLs); err != nil {
		p.Logger.Debug("poller: readability target rejected by urlcheck", "url", target, "err", err)
		return
	}
	// Re-validate on every redirect hop: the initial urlcheck only covers
	// `target`, but a publisher-controlled page can 30x to a private/metadata
	// address. Mirror the SSRF guard wired into the feed Fetcher + discovery
	// client.
	client := &http.Client{
		Timeout:   15 * time.Second,
		Transport: urlcheck.GuardedTransport(p.Config.AllowPrivateURLs),
		CheckRedirect: feed.RedirectGuard(func(rawURL string) error {
			return urlcheck.Check(rctx, rawURL, p.Config.AllowPrivateURLs)
		}),
	}
	r, err := feed.ExtractFromURL(rctx, client, target)
	if err != nil {
		p.Logger.Debug("poller: readability failed", "url", target, "err", err)
		return
	}
	cleanHTML := feed.StripPublisherAds(stripCommentsResidue(r.HTML), target)
	cleanText := strings.TrimSpace(r.Text)
	if len(cleanText) < len(strings.TrimSpace(a.ContentText)) {
		// Worse than what we already had — keep the original.
		return
	}
	a.ContentHTML = cleanHTML
	a.ContentText = cleanText
	if a.ImageURL == "" && r.ImageURL != "" {
		a.ImageURL = r.ImageURL
	}
	a.ContentHash = feed.ContentHash(a.URL, a.Title, a.ContentText)
}

// applyFiltersForUser fetches a user's enabled filters and applies them to the
// just-ingested article. Errors are logged but never fail ingest.
func (p *Poller) applyFiltersForUser(ctx context.Context, userID int64, a models.Article) {
	fs, err := p.Store.ListActiveFilters(ctx, userID)
	if err != nil {
		p.Logger.Warn("poller: list filters", "user_id", userID, "err", err)
		return
	}
	if len(fs) == 0 {
		return
	}
	out := filters.Apply(fs, a, time.Now())
	if !out.Any() {
		return
	}
	if out.MarkRead {
		if err := p.Store.SetRead(ctx, userID, []int64{a.ID}, true); err != nil {
			p.Logger.Warn("poller: filter mark_read", "user_id", userID, "article_id", a.ID, "err", err)
		}
	}
	if out.Star {
		if err := p.Store.SetStarred(ctx, userID, a.ID, true); err != nil {
			p.Logger.Warn("poller: filter star", "user_id", userID, "article_id", a.ID, "err", err)
		}
	}
	for _, tag := range out.Tags {
		if err := p.Store.AddArticleTag(ctx, userID, a.ID, tag); err != nil {
			p.Logger.Warn("poller: filter tag", "user_id", userID, "article_id", a.ID, "tag", tag, "err", err)
		}
	}
	for _, boardID := range out.BoardIDs {
		if err := p.Store.AddArticleToBoard(ctx, userID, boardID, a.ID); err != nil {
			// AddArticleToBoard already checks board ownership — cross-user
			// safety. A miss returns ErrNotFound which we silently swallow.
			if !errors.Is(err, store.ErrNotFound) {
				p.Logger.Warn("poller: filter add_to_board", "user_id", userID, "article_id", a.ID, "board_id", boardID, "err", err)
			}
		}
	}
}

func (p *Poller) summaryWorker(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case id, ok := <-p.summaryCh:
			if !ok {
				return
			}
			p.summarizeOne(ctx, id)
		}
	}
}

// summaryBackfillLimit caps how many articles are enqueued for summarization
// at startup. SummaryQueue (256) is the steady-state channel buffer; loading
// the full backlog at boot would saturate Ollama for long stretches on a fresh
// install or after a model change.
const summaryBackfillLimit = 20

// enqueuePendingSummaries reads articles with no summary_model from the store
// and pushes them onto the summary worker channel. Bounded by the channel
// buffer; runs in its own goroutine so it never blocks startup.
func (p *Poller) enqueuePendingSummaries(ctx context.Context) {
	// Summaries off: don't refill the queue — the worker would only stamp what
	// we handed it, tick after tick. Drain instead of merely standing down.
	//
	// The drain is not belt-and-braces, it is the ONLY convergence path while
	// the switch is off. Nothing else stamps a pending row: the settings
	// handler's drain runs on the request context and is warn-and-continue, so
	// an aborted PATCH or a DB error leaves the setting off with the backlog
	// still NULL; ids already sitting in summaryCh are dropped on the floor at
	// shutdown (Run returns on ctx.Done() without draining the buffer); and the
	// startup heal below is gated on Summarizer == nil, which no longer happens
	// in production now that EMBER_DISABLE_SUMMARIES only seeds a setting. In
	// every one of those cases the rows would stay invisible behind the summary
	// gate and pinned in "Summarizing N articles" across restarts — issue #198
	// verbatim, including the reporter's "restarting the container did not
	// clear it". Run calls this at startup and on every tick, so this one call
	// closes all of them. The UPDATE matches no rows when nothing is pending.
	if !p.summariesEnabled(ctx) {
		p.stampPendingDisabled(ctx)
		return
	}
	ids, err := p.Store.ListUnsummarizedIDs(ctx, min(summaryBackfillLimit, p.Config.SummaryQueue))
	if err != nil {
		p.Logger.Warn("poller: backfill summary queue", "err", err)
		return
	}
	if len(ids) == 0 {
		return
	}
	p.Logger.Info("poller: backfilling summary queue", "pending", len(ids))
	for _, id := range ids {
		select {
		case <-ctx.Done():
			return
		case p.summaryCh <- id:
		default:
			return
		}
	}
}

// stampPendingDisabled finalizes articles left unstamped: those a previous run
// stranded with no summarizer configured, and — since the switch became a
// runtime setting — the whole pending backlog whenever summaries are off, which
// is why enqueuePendingSummaries calls it instead of merely standing down.
func (p *Poller) stampPendingDisabled(ctx context.Context) {
	n, err := p.Store.MarkUnsummarizedDisabled(ctx)
	if err != nil {
		p.Logger.Warn("poller: stamp pending summaries disabled", "err", err)
		return
	}
	if n > 0 {
		p.Logger.Info("poller: finalized articles left unstamped by a previous run", "count", n)
	}
}

// summarizeOne attempts to summarize one article. On any failure (LLM down,
// empty output, persistence error) we still stamp summary_model='skipped' so
// the article becomes visible in the list — better to show a story without a
// summary card than to hide it forever.
func (p *Poller) summarizeOne(ctx context.Context, articleID int64) {
	art, err := p.Store.GetArticle(ctx, articleID)
	if err != nil {
		// Counted in both, so summaries_errored stays a subset of summaries_total.
		p.Metrics.SummariesTotal.Add(1)
		p.Metrics.SummariesErrored.Add(1)
		return
	}
	if art.SummaryModel != "" {
		return // A stale duplicate queue entry must not spend another LLM call.
	}
	p.Metrics.SummariesTotal.Add(1)
	if p.Summarizer == nil {
		// No summarizer configured — mark skipped so the article still shows.
		p.markSkipped(ctx, articleID)
		return
	}
	// Summaries switched off at runtime (issue #198), or the selected backend
	// not yet configured (issue #200 — a hosted backend picked before its API
	// key was pasted in). Checked HERE, at the consumer, for the same reason
	// the per-feed opt-out below is: every enqueue path leaves summary_model
	// NULL, and this is the one place that sees them all.
	//
	// Stamping 'disabled' rather than 'skipped' is what makes the unconfigured
	// case recoverable: 'skipped' is terminal and only a manual Resummarize
	// undoes it, whereas Requeue puts every 'disabled' article back in line the
	// moment the backend is finished.
	//
	// Stamping 'disabled' rather than leaving the row pending is load-bearing:
	// a pending row is invisible until the grace window lapses and is re-queued
	// on every tick, which is exactly the "stuck at Summarizing 314 articles"
	// symptom in the issue. A terminal marker makes the article readable now
	// and drains the queue.
	if !p.summariesEnabled(ctx) {
		if err := p.Store.UpdateSummary(ctx, articleID, "", "disabled"); err != nil {
			p.Logger.Warn("poller: stamp summary_model=disabled", "article_id", articleID, "err", err)
		}
		return
	}
	// Per-feed opt-out (issue #163). This check lives HERE, at the consumer,
	// rather than at the ingest enqueue, because an article reaches the queue
	// from several places that all leave summary_model NULL — poller ingest,
	// the email inbox, ClearAllSummaries, ResetSummariesByFeed, and the manual
	// re-enqueue behind Resummarize — and enqueuePendingSummaries feeds every
	// one of them to the model on each tick. Deciding once here covers them all.
	//
	// Stamping 'excluded' rather than leaving NULL is load-bearing:
	// ListUnsummarizedIDs selects on an empty summary_model, so a NULL row would
	// be re-queued forever. A non-empty marker also satisfies the summary gate,
	// so the article becomes visible immediately instead of waiting out the
	// grace window, and drops out of the "Summarizing N articles" count.
	if suppressed, err := p.Store.FeedSummariesSuppressed(ctx, art.FeedID); err != nil {
		p.Logger.Warn("poller: summary opt-out check failed", "article_id", articleID, "err", err)
	} else if suppressed {
		if err := p.Store.UpdateSummary(ctx, articleID, "", "excluded"); err != nil {
			p.Logger.Warn("poller: stamp summary_model=excluded", "article_id", articleID, "err", err)
		}
		return
	}
	// On-demand mode (issue #199): don't spend inference until a reader signals
	// they mean to read this. The gate consults ArticleSummaryRequested — whether
	// the article is actually starred, saved for later, or pinned to a
	// summarize=1 board — rather than the 'deferred' marker itself: the marker
	// is cleared by RequestSummary purely to get the article picked up promptly,
	// and re-checking the marker here would just have this same gate re-stamp
	// 'deferred' on the very next pass, before the summarizer ever ran. Keying
	// off the marks instead is also robust to the in-memory queue dropping ids
	// under load — a dropped id just means the gate answers the same way again
	// next tick.
	//
	// Stamping 'deferred' rather than leaving the row pending is load-bearing
	// for the same reason 'excluded' is above — a pending row is hidden behind
	// the summary gate, counted in "Summarizing N articles", and re-queued on
	// every tick. A terminal marker makes the article readable now and keeps
	// the queue short enough that a summary requested later is ready quickly.
	//
	// On a lookup error this deliberately falls through to summarizing:
	// matches FeedSummariesSuppressed's fail-open above, and is the recoverable
	// direction — a wasted summary is cheaper than an article that silently
	// never gets one.
	globalMode := p.Store.ResolveSummarizeMode(ctx, p.Config.SummarizeModeFallback)
	mode, err := p.Store.FeedSummarizeMode(ctx, art.FeedID, globalMode)
	if err != nil {
		p.Logger.Warn("poller: summarize mode lookup failed", "article_id", articleID, "err", err)
	} else if mode == store.ModeOnDemand {
		requested, err := p.Store.ArticleSummaryRequested(ctx, articleID)
		if err != nil {
			p.Logger.Warn("poller: summary request check failed", "article_id", articleID, "err", err)
		} else if !requested {
			if err := p.Store.UpdateSummary(ctx, articleID, "", "deferred"); err != nil {
				p.Logger.Warn("poller: stamp summary_model=deferred", "article_id", articleID, "err", err)
			}
			return
		}
	}
	// One deadline per article, covering the backend call and the client's
	// internal retry. Resolved per call so an admin's change lands on the next
	// article; without it the deadline lived on the HTTP client, where a
	// timeout left ctx.Err() nil and the retry regenerated the whole article
	// a second time (issue #201).
	secs := p.Store.ResolveSummaryTimeoutSeconds(ctx, p.Config.SummaryTimeoutSecondsFallback)
	sctx, cancel := context.WithTimeout(ctx, time.Duration(secs)*time.Second)
	res, model, err := p.Summarizer.Summarize(sctx, art.Title, art.ContentText)
	cancel()
	if err != nil {
		p.Metrics.SummariesErrored.Add(1)
		p.Logger.Warn("poller: summarize failed", "article_id", articleID, "err", err)
		p.markSkipped(ctx, articleID)
		return
	}
	joined := joinResult(res)
	if joined == "" {
		p.Metrics.SummariesErrored.Add(1)
		p.markSkipped(ctx, articleID)
		return
	}
	if err := p.Store.UpdateSummary(ctx, articleID, joined, model); err != nil {
		p.Metrics.SummariesErrored.Add(1)
		p.Logger.Warn("poller: persist summary", "article_id", articleID, "err", err)
	}
	// Persist the cleaned body if the model returned one. Wrapped in
	// paragraphs so the Reader's prose styling kicks in (the LLM emits plain
	// text, not HTML).
	if cleaned := strings.TrimSpace(res.Cleaned); cleaned != "" {
		// cleaned_html is rendered via {@html}; sanitize the model output (a
		// prompt-injected feed could coax HTML out of the summarizer) before it
		// is paragraphized and stored.
		html := feed.SanitizeHTML(paragraphizePlain(cleaned))
		if err := p.Store.UpdateCleanedHTML(ctx, articleID, html); err != nil {
			p.Logger.Warn("poller: persist cleaned_html", "article_id", articleID, "err", err)
		}
	}
}

// paragraphizePlain wraps blank-line-separated chunks of plain text in <p>
// tags. The summarizer returns CLEANED as prose, not HTML, so we re-introduce
// paragraph breaks for the Reader's body styling. HTML special characters
// are escaped to keep this safe to render with {@html}.
func paragraphizePlain(s string) string {
	chunks := strings.Split(s, "\n\n")
	var b strings.Builder
	for _, c := range chunks {
		c = strings.TrimSpace(c)
		if c == "" {
			continue
		}
		// Escape & < > and convert single newlines inside a paragraph to <br>.
		c = htmlEscape(c)
		c = strings.ReplaceAll(c, "\n", "<br>")
		b.WriteString("<p>")
		b.WriteString(c)
		b.WriteString("</p>")
	}
	return b.String()
}

func htmlEscape(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
	return r.Replace(s)
}

// markSkipped writes summary_model='skipped' so the article shows in lists
// even though we couldn't summarize it.
func (p *Poller) markSkipped(ctx context.Context, articleID int64) {
	if err := p.Store.UpdateSummary(ctx, articleID, "", "skipped"); err != nil {
		p.Logger.Warn("poller: mark skipped", "article_id", articleID, "err", err)
	}
}

// joinResult flattens a summarize.Result into the stored summary text:
// the paragraph followed by a blank line followed by one "• " bullet per line.
// The reader splits on the first "• " line to recover the structure.
func joinResult(r summarize.Result) string {
	var b strings.Builder
	para := strings.TrimSpace(r.Paragraph)
	if para != "" {
		b.WriteString(para)
	}
	if len(r.Bullets) > 0 {
		if para != "" {
			b.WriteString("\n\n")
		}
		for i, bullet := range r.Bullets {
			if i > 0 {
				b.WriteByte('\n')
			}
			b.WriteString("• ")
			b.WriteString(bullet)
		}
	}
	return b.String()
}

func ptr[T any](v T) *T { return &v }
