package poller

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/brandonhon/ember/internal/feed"
	"github.com/brandonhon/ember/internal/models"
	"github.com/brandonhon/ember/internal/store"
	"github.com/brandonhon/ember/internal/summarize"
)

// fakeFetcher returns a fixed body and tracks call counts.
type fakeFetcher struct {
	body         []byte
	etag         string
	lastModified string
	fail         bool
	notModified  bool
	calls        atomic.Int64
}

func (f *fakeFetcher) Fetch(_ context.Context, _, _, _ string) (feed.FetchResult, error) {
	f.calls.Add(1)
	if f.fail {
		return feed.FetchResult{StatusCode: 500}, errors.New("boom")
	}
	if f.notModified {
		return feed.FetchResult{Changed: false, StatusCode: 304, ETag: f.etag, LastModified: f.lastModified}, nil
	}
	return feed.FetchResult{
		Changed:      true,
		Body:         f.body,
		ETag:         f.etag,
		LastModified: f.lastModified,
		StatusCode:   200,
	}, nil
}

func mkPoller(t *testing.T, ff Fetcher) *Poller {
	t.Helper()
	st := store.NewTest(t)
	lg := slog.New(slog.NewTextHandler(io.Discard, nil))
	return New(st, ff, summarize.Noop{}, Config{
		Tick:        time.Millisecond,
		Concurrency: 2,
		// Production default: EMBER_DISABLE_SUMMARIES unset, no admin override.
		SummariesEnabledFallback: true,
	}, lg)
}

// readSampleRSS returns ../feed/testdata/sample.rss with its pubDates moved to
// an hour ago. The fixture's fixed dates eventually fall past
// store.RetentionHours, and the poller skips entries the pruner would delete.
func readSampleRSS(t *testing.T) []byte {
	t.Helper()
	body, err := os.ReadFile("../feed/testdata/sample.rss")
	if err != nil {
		t.Fatal(err)
	}
	recent := "<pubDate>" + time.Now().Add(-time.Hour).UTC().Format(time.RFC1123) + "</pubDate>"
	return regexp.MustCompile(`<pubDate>[^<]*</pubDate>`).ReplaceAll(body, []byte(recent))
}

func seedFeed(t *testing.T, st *store.Store) models.Feed {
	t.Helper()
	f, err := st.UpsertFeed(context.Background(), models.Feed{
		URL: "https://test.local/feed", Title: "Test",
	})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// seedSubscribedFeed is seedFeed plus a subscriber: FeedsDue skips
// subscriber-less feeds, so anything driven by Tick/Run needs one.
func seedSubscribedFeed(t *testing.T, st *store.Store) models.Feed {
	t.Helper()
	f := seedFeed(t, st)
	u, err := st.CreateUser(context.Background(), models.User{Username: "seed-subscriber", PasswordHash: "h"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Subscribe(context.Background(), models.Subscription{UserID: u.ID, FeedID: f.ID}); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestPoller_TickInsertsArticles(t *testing.T) {
	body := readSampleRSS(t)
	ff := &fakeFetcher{body: body, etag: `"v1"`, lastModified: "now"}
	p := mkPoller(t, ff)
	f := seedSubscribedFeed(t, p.Store)

	p.Tick(context.Background())
	if p.Metrics.NewArticlesTotal.Load() == 0 {
		t.Fatalf("no articles inserted")
	}

	updated, err := p.Store.GetFeed(context.Background(), f.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.ETag != `"v1"` {
		t.Errorf("etag not stored: %q", updated.ETag)
	}
	if updated.LastFetched == 0 {
		t.Error("last_fetched not updated")
	}
	if updated.NextFetch <= updated.LastFetched {
		t.Errorf("next_fetch (%d) should be after last_fetched (%d)", updated.NextFetch, updated.LastFetched)
	}

	// Second tick should dedup — but next_fetch is in the future so we have
	// to force the cutoff or refresh directly.
	if err := p.RefreshFeed(context.Background(), f.ID); err != nil {
		t.Fatal(err)
	}
	// Counter only goes up on inserts, so it should remain unchanged.
	if got := p.Metrics.NewArticlesTotal.Load(); got != 2 {
		t.Errorf("second tick inserted new rows: NewArticlesTotal=%d, want 2", got)
	}
}

// TestPoller_InitialBacklogGate verifies the first-ingest gate drops items
// older than the configured window but keeps recent ones, and that a
// SECOND poll of the same feed (LastFetched != 0) lets stale items through.
func TestPoller_InitialBacklogGate(t *testing.T) {
	// Two items: one ~1h old (within a 48h window) and one ~7d old (outside).
	freshTime := time.Now().Add(-1 * time.Hour).UTC().Format(time.RFC1123)
	oldTime := time.Now().Add(-7 * 24 * time.Hour).UTC().Format(time.RFC1123)
	body := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0"><channel>
<title>Backlog Test</title>
<link>https://test.local/</link>
<description>x</description>
<item>
  <title>Fresh post</title>
  <link>https://test.local/fresh</link>
  <guid isPermaLink="false">backlog-fresh</guid>
  <pubDate>` + freshTime + `</pubDate>
  <description>fresh</description>
</item>
<item>
  <title>Ancient post</title>
  <link>https://test.local/ancient</link>
  <guid isPermaLink="false">backlog-old</guid>
  <pubDate>` + oldTime + `</pubDate>
  <description>old</description>
</item>
</channel></rss>`)

	ff := &fakeFetcher{body: body, etag: `"v1"`}
	st := store.NewTest(t)
	lg := slog.New(slog.NewTextHandler(io.Discard, nil))
	p := New(st, ff, summarize.Noop{}, Config{
		Tick:                        time.Millisecond,
		Concurrency:                 1,
		InitialBacklogHoursFallback: 48,
	}, lg)
	f := seedFeed(t, p.Store)

	// First ingest: gate should drop the ancient item, keep the fresh one.
	if err := p.RefreshFeed(context.Background(), f.ID); err != nil {
		t.Fatal(err)
	}
	if got := p.Metrics.NewArticlesTotal.Load(); got != 1 {
		t.Errorf("first ingest: expected 1 article through the gate, got %d", got)
	}

	// Second poll (LastFetched != 0 now). Gate is bypassed — but the old
	// item is already known via dedup, so the count shouldn't bump. Verify
	// that bypassing the gate is the path by adding a NEW old item.
	freshTime2 := time.Now().Add(-30 * time.Minute).UTC().Format(time.RFC1123)
	// Outside the 48h gate but inside retention, so only the gate could drop it.
	oldTime2 := time.Now().Add(-3 * 24 * time.Hour).UTC().Format(time.RFC1123)
	ff.body = []byte(`<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0"><channel>
<title>Backlog Test</title>
<link>https://test.local/</link>
<description>x</description>
<item>
  <title>Another fresh</title>
  <link>https://test.local/fresh2</link>
  <guid isPermaLink="false">backlog-fresh-2</guid>
  <pubDate>` + freshTime2 + `</pubDate>
  <description>fresh2</description>
</item>
<item>
  <title>Another ancient</title>
  <link>https://test.local/ancient2</link>
  <guid isPermaLink="false">backlog-old-2</guid>
  <pubDate>` + oldTime2 + `</pubDate>
  <description>old2</description>
</item>
</channel></rss>`)
	ff.etag = `"v2"`
	if err := p.RefreshFeed(context.Background(), f.ID); err != nil {
		t.Fatal(err)
	}
	// First call inserted 1; second call should add both new items (gate off).
	if got := p.Metrics.NewArticlesTotal.Load(); got != 3 {
		t.Errorf("second poll should bypass gate: NewArticlesTotal=%d, want 3", got)
	}
}

// TestPoller_BacklogGateZeroDisables: when the resolved window is 0, the
// gate is off even on first ingest.
func TestPoller_BacklogGateZeroDisables(t *testing.T) {
	// Older than the default gate window but inside retention.
	oldTime := time.Now().Add(-3 * 24 * time.Hour).UTC().Format(time.RFC1123)
	body := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0"><channel>
<title>Backlog Off</title>
<link>https://test.local/</link>
<description>x</description>
<item>
  <title>Ancient post</title>
  <link>https://test.local/ancient</link>
  <guid isPermaLink="false">zero-gate-old</guid>
  <pubDate>` + oldTime + `</pubDate>
  <description>old</description>
</item>
</channel></rss>`)
	ff := &fakeFetcher{body: body, etag: `"v1"`}
	st := store.NewTest(t)
	lg := slog.New(slog.NewTextHandler(io.Discard, nil))
	p := New(st, ff, summarize.Noop{}, Config{
		Tick:                        time.Millisecond,
		Concurrency:                 1,
		InitialBacklogHoursFallback: 0, // gate disabled
	}, lg)
	f := seedFeed(t, p.Store)
	if err := p.RefreshFeed(context.Background(), f.ID); err != nil {
		t.Fatal(err)
	}
	if got := p.Metrics.NewArticlesTotal.Load(); got != 1 {
		t.Errorf("with gate disabled, ancient article should ingest; got %d", got)
	}
}

func TestPoller_FetchErrorBacksOff(t *testing.T) {
	ff := &fakeFetcher{fail: true}
	p := mkPoller(t, ff)
	f := seedSubscribedFeed(t, p.Store)

	p.Tick(context.Background())

	updated, err := p.Store.GetFeed(context.Background(), f.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.ErrorCount != 1 {
		t.Errorf("error_count = %d", updated.ErrorCount)
	}
	if updated.LastError == "" {
		t.Error("last_error empty")
	}
	if updated.NextFetch <= p.Config.Now().Unix() {
		t.Errorf("next_fetch not backed off")
	}
	if p.Metrics.FetchesErrored.Load() != 1 {
		t.Errorf("FetchesErrored = %d", p.Metrics.FetchesErrored.Load())
	}
}

func TestPoller_NotModifiedSkipsParse(t *testing.T) {
	ff := &fakeFetcher{notModified: true, etag: `"same"`}
	p := mkPoller(t, ff)
	f := seedFeed(t, p.Store)

	p.Tick(context.Background())

	if p.Metrics.NewArticlesTotal.Load() != 0 {
		t.Errorf("304 should yield no new articles")
	}
	updated, _ := p.Store.GetFeed(context.Background(), f.ID)
	if updated.ErrorCount != 0 {
		t.Errorf("304 shouldn't increment error count")
	}
}

func TestPoller_RefreshFeedNotFound(t *testing.T) {
	ff := &fakeFetcher{}
	p := mkPoller(t, ff)
	if err := p.RefreshFeed(context.Background(), 9999); err == nil {
		t.Error("expected error for missing feed")
	}
}

// "Refresh feeds now" and per-feed refresh call RefreshFeed directly, bypassing
// FeedsDue. A synthetic non-http(s) feed (TT-RSS import, email inbox) must not
// be fetched, and must not be un-parked by a recorded failure.
func TestPoller_RefreshFeedSkipsNonHTTPFeed(t *testing.T) {
	ff := &fakeFetcher{fail: true}
	p := mkPoller(t, ff)
	ctx := context.Background()
	parked := time.Now().Add(100 * 365 * 24 * time.Hour).Unix()
	f, err := p.Store.UpsertFeed(ctx, models.Feed{URL: "ttrss-import://1", Title: "Imported", NextFetch: parked})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.RefreshFeed(ctx, f.ID); err != nil {
		t.Fatal(err)
	}
	if n := ff.calls.Load(); n != 0 {
		t.Errorf("fetcher called %d times for a non-http feed", n)
	}
	got, _ := p.Store.GetFeed(ctx, f.ID)
	if got.ErrorCount != 0 || got.LastError != "" || got.NextFetch != parked {
		t.Errorf("non-http feed bookkeeping changed: errors=%d last_error=%q next_fetch=%d (want %d)",
			got.ErrorCount, got.LastError, got.NextFetch, parked)
	}
}

func TestPoller_RunGracefulShutdown(t *testing.T) {
	body := readSampleRSS(t)
	ff := &fakeFetcher{body: body, etag: `"v1"`}
	p := mkPoller(t, ff)
	p.Config.SummaryWorker = true
	_ = seedFeed(t, p.Store)

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	done := make(chan struct{})
	go func() {
		p.Run(ctx)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return after ctx cancel")
	}
	if p.Metrics.TicksTotal.Load() == 0 {
		t.Error("no ticks ran")
	}
}

// TestPoller_ExtractArticle_NoNewContent verifies that ExtractArticle returns
// store.ErrNoNewContent when readability can't improve on the stored body.
// We force this by feeding an article that already has a long body; the
// noop fakeFetcher means enrichWithReadability would try to fetch an external
// URL and fail (or return less) — either way, no overwrite.
func TestPoller_ExtractArticle_NoNewContent(t *testing.T) {
	ff := &fakeFetcher{body: []byte(""), etag: `"v1"`}
	st := store.NewTest(t)
	lg := slog.New(slog.NewTextHandler(io.Discard, nil))
	p := New(st, ff, summarize.Noop{}, Config{Tick: time.Millisecond, Concurrency: 1, AllowPrivateURLs: true}, lg)
	f := seedFeed(t, p.Store)

	// Insert an article with a generous body. URL points to a host that won't
	// resolve in tests; readability will fail and ExtractArticle should detect
	// "after == before" and return ErrNoNewContent.
	body := strings.Repeat("paragraph text ", 100)
	a := models.Article{
		FeedID: f.ID, GUID: "g-extract", Title: "T", URL: "https://does-not-resolve.test/post",
		ContentText: body, ContentHash: "h-extract", PublishedAt: time.Now().Unix(),
	}
	stored, _, err := st.UpsertArticle(context.Background(), a)
	if err != nil {
		t.Fatal(err)
	}

	err = p.ExtractArticle(context.Background(), stored.ID)
	if !errors.Is(err, store.ErrNoNewContent) {
		t.Errorf("expected ErrNoNewContent when readability can't improve body; got %v", err)
	}
}

// TestPoller_ExtractArticle_NotFound: missing article → store.ErrNotFound.
func TestPoller_ExtractArticle_NotFound(t *testing.T) {
	ff := &fakeFetcher{}
	p := mkPoller(t, ff)
	err := p.ExtractArticle(context.Background(), 999999)
	if !errors.Is(err, store.ErrNotFound) {
		t.Errorf("expected ErrNotFound for missing article; got %v", err)
	}
}

// TestPoller_EnrichmentFiresOnMidSizeExcerpt locks in the <600 char threshold
// from PR #49. A feed delivers a 500-char excerpt (over the original 200 and
// the intermediate 400 gates; under the current 600) with a link to a real
// article page; the poller should run readability against that URL during
// first-ingest and replace the stored body with the longer extracted version.
func TestPoller_EnrichmentFiresOnMidSizeExcerpt(t *testing.T) {
	// httptest server serves a long article page at /post. The body is large
	// enough that go-readability will return many times more text than the
	// 500-char feed excerpt — so the "after > before" assertion is robust to
	// readability's whitespace normalization / chrome stripping.
	longBody := strings.Repeat("The quick brown fox jumps over the lazy dog. ", 80)
	articleHTML := `<!doctype html><html><head><title>Long article</title></head>` +
		`<body><article><h1>Long article</h1><p>` + longBody + `</p></article></body></html>`
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(articleHTML))
	}))
	defer ts.Close()

	// Build a 500-char excerpt. Over the old <400 gate, under the current
	// <600 gate — exactly the band PR #49 was designed to catch.
	excerpt := strings.Repeat("excerpt text content ", 30)[:500]
	if len(excerpt) != 500 {
		t.Fatalf("test setup: excerpt should be exactly 500 chars, got %d", len(excerpt))
	}

	body := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0"><channel>
<title>Threshold Test</title>
<link>` + ts.URL + `</link>
<description>x</description>
<item>
  <title>Mid-size excerpt article</title>
  <link>` + ts.URL + `/post</link>
  <guid isPermaLink="false">threshold-mid</guid>
  <description>` + excerpt + `</description>
</item>
</channel></rss>`)

	ff := &fakeFetcher{body: body, etag: `"v1"`}
	st := store.NewTest(t)
	lg := slog.New(slog.NewTextHandler(io.Discard, nil))
	p := New(st, ff, summarize.Noop{}, Config{
		Tick:        time.Millisecond,
		Concurrency: 1,
		// Production parity: enrichment ON, urlcheck allows the loopback
		// httptest endpoint.
		EnrichOnIngest:   true,
		AllowPrivateURLs: true,
	}, lg)
	f := seedFeed(t, p.Store)

	if err := p.RefreshFeed(context.Background(), f.ID); err != nil {
		t.Fatal(err)
	}

	// Look up the inserted article by guid (no user-scope filter; we're
	// asserting on the shared articles row).
	var contentText string
	err := st.DB.QueryRowContext(context.Background(),
		`SELECT IFNULL(content_text,'') FROM articles WHERE feed_id = ? AND guid = ?`,
		f.ID, "threshold-mid").Scan(&contentText)
	if err != nil {
		t.Fatalf("look up ingested article: %v", err)
	}

	if len(contentText) <= len(excerpt) {
		t.Errorf("readability didn't run: content_text len=%d, excerpt len=%d — gate should have fired at 500 < 600",
			len(contentText), len(excerpt))
	}
	t.Logf("excerpt=%d chars, content_text after enrich=%d chars (Δ=+%d)",
		len(excerpt), len(contentText), len(contentText)-len(excerpt))
}

// TestPoller_StripsBleepingComputerAds locks in the wiring + host gate: a
// BleepingComputer-hosted item with a full body (skips enrichment, so no
// network) carries a sponsored block (ad image under bleepstatic.com/c/ + a
// hubs.li CTA). The ingest cleaning step must strip it end-to-end while keeping
// the editorial text. Guards the feed.StripPublisherAds call sites in ingest.
func TestPoller_StripsBleepingComputerAds(t *testing.T) {
	pub := time.Now().Add(-1 * time.Hour).UTC().Format(time.RFC1123)
	// >600 chars of editorial text so shouldEnrich is false (no readability fetch).
	ed := "The Texas Parks and Wildlife Department disclosed a data breach affecting more than three million license holders, exposing names and addresses abusable in phishing. "
	body := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:content="http://purl.org/rss/1.0/modules/content/"><channel>
<title>BleepingComputer</title>
<link>https://www.bleepingcomputer.com/</link>
<description>x</description>
<item>
  <title>Texas govt data breach</title>
  <link>https://www.bleepingcomputer.com/news/security/texas-govt-data-breach/</link>
  <guid isPermaLink="false">bc-ad-test</guid>
  <pubDate>` + pub + `</pubDate>
  <content:encoded><![CDATA[<p>` + ed + ed + ed + ed + `</p>
<div><p><a href="https://hubs.li/Q04jQ9z40"><img src="https://www.bleepstatic.com/c/p/bas-report.jpg"/></a></p>
<div><h2><a href="https://hubs.li/Q04jQ9z40">Test every layer before attackers do</a></h2><p>Security teams log 54% of attacks.</p></div></div>]]></content:encoded>
</item>
</channel></rss>`)

	ff := &fakeFetcher{body: body, etag: `"v1"`}
	p := mkPoller(t, ff)
	f := seedFeed(t, p.Store)
	if err := p.RefreshFeed(context.Background(), f.ID); err != nil {
		t.Fatal(err)
	}
	var contentHTML string
	if err := p.Store.DB.QueryRowContext(context.Background(),
		`SELECT IFNULL(content_html,'') FROM articles WHERE feed_id = ? AND guid = ?`,
		f.ID, "bc-ad-test").Scan(&contentHTML); err != nil {
		t.Fatalf("look up ingested article: %v", err)
	}
	for _, gone := range []string{"bleepstatic.com/c/", "hubs.li", "Test every layer"} {
		if strings.Contains(contentHTML, gone) {
			t.Errorf("ad not stripped through ingest: %q present\n%s", gone, contentHTML)
		}
	}
	if !strings.Contains(contentHTML, "Texas Parks and Wildlife") {
		t.Errorf("editorial content lost through ingest:\n%s", contentHTML)
	}
}

func TestStripCommentsResidue(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{`<p>Real paragraph one.</p><p>Comments</p>`, `<p>Real paragraph one.</p>`},
		{`<p>Body.</p><p><a href="https://example.com">Comments (12)</a></p>`, `<p>Body.</p>`},
		{`<li>View Comments</li>`, ``},
		{`<p>Continue reading</p>`, ``},
		{`<p>Real paragraph with the word comments inside it should stay.</p>`, `<p>Real paragraph with the word comments inside it should stay.</p>`},
	}
	for _, c := range cases {
		got := stripCommentsResidue(c.in)
		if got != c.want {
			t.Errorf("stripCommentsResidue(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestFirstExternalLink(t *testing.T) {
	html := `<p><a href="https://example.com/article">Source</a></p><p><a href="https://lobste.rs/s/xyz/article">Comments</a></p>`
	got := firstExternalLink(html, "https://lobste.rs/s/xyz/article")
	if got != "https://example.com/article" {
		t.Errorf("firstExternalLink = %q, want https://example.com/article", got)
	}
}

func TestPoller_ShouldEnrich(t *testing.T) {
	p := &Poller{}
	cases := []struct {
		name string
		a    models.Article
		want bool
	}{
		{"hn-style link list", models.Article{
			URL:         "https://example.test/post",
			ContentText: "Article URL: https://example.test/post Comments URL: https://news.ycombinator.com/item?id=1",
		}, true},
		{"too short", models.Article{
			URL: "https://x.test", ContentText: "Just three words.",
		}, true},
		{"empty url skipped", models.Article{
			URL: "", ContentText: "short",
		}, false},
		{"long real body", models.Article{
			URL:         "https://blog.test/post",
			ContentText: strings.Repeat("This is real article text with substance. ", 20),
		}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := p.shouldEnrich(c.a); got != c.want {
				t.Errorf("shouldEnrich(%q) = %v, want %v", c.a.ContentText[:min(40, len(c.a.ContentText))], got, c.want)
			}
		})
	}
}

func TestPoller_FiltersApplyAtIngest(t *testing.T) {
	body := readSampleRSS(t)
	ff := &fakeFetcher{body: body}
	p := mkPoller(t, ff)

	// Two users subscribed to the same feed; only Alice has a filter that
	// marks "Hello"-titled articles read.
	alice, _ := p.Store.CreateUser(context.Background(), models.User{Username: "alice", PasswordHash: "h"})
	bob, _ := p.Store.CreateUser(context.Background(), models.User{Username: "bob", PasswordHash: "h"})
	f := seedFeed(t, p.Store)
	_, _ = p.Store.Subscribe(context.Background(), models.Subscription{UserID: alice.ID, FeedID: f.ID})
	_, _ = p.Store.Subscribe(context.Background(), models.Subscription{UserID: bob.ID, FeedID: f.ID})

	_, err := p.Store.CreateFilter(context.Background(), models.Filter{
		UserID: alice.ID, Name: "mark Hello read", Action: "mark_read",
		MatchJSON: `{"field":"title","op":"contains","value":"Hello"}`,
		Enabled:   true,
	})
	if err != nil {
		t.Fatal(err)
	}

	p.Tick(context.Background())

	// The sample.rss has an article titled "Hello world from RSS" — Alice's
	// state row should be is_read=1; Bob's should be untouched.
	aliceUnread, _ := p.Store.CountUnread(context.Background(), alice.ID, 0, 0)
	bobUnread, _ := p.Store.CountUnread(context.Background(), bob.ID, 0, 0)
	if aliceUnread >= bobUnread {
		t.Errorf("expected alice's filter to drop her unread below bob's; alice=%d bob=%d",
			aliceUnread, bobUnread)
	}
}

func TestPoller_SummaryWorkerPersistsSummary(t *testing.T) {
	body := readSampleRSS(t)
	ff := &fakeFetcher{body: body}
	p := mkPoller(t, ff)
	p.Config.SummaryWorker = true
	_ = seedSubscribedFeed(t, p.Store)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		p.Run(ctx)
		close(done)
	}()

	// Wait until at least one summary row is actually persisted with model=noop.
	deadline := time.Now().Add(3 * time.Second)
	var rowCount int
	for time.Now().Before(deadline) {
		_ = p.Store.DB.QueryRowContext(context.Background(),
			`SELECT COUNT(*) FROM articles WHERE summary_model = 'noop' AND IFNULL(summary,'') <> ''`).Scan(&rowCount)
		if rowCount > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done

	if rowCount == 0 {
		t.Fatalf("no summary rows persisted; SummariesTotal=%d Errored=%d",
			p.Metrics.SummariesTotal.Load(), p.Metrics.SummariesErrored.Load())
	}
}

// With no summarizer, ingest stamps each new article 'disabled' using the poll
// context — so a SIGTERM between the INSERT and the stamp strands the row at
// NULL, and nothing retries it. Run must heal those rows at startup, the same
// way the summary-queue backfill does when a summarizer IS configured.
func TestPoller_RunHealsStrandedArticlesWhenSummariesDisabled(t *testing.T) {
	st := store.NewTest(t)
	lg := slog.New(slog.NewTextHandler(io.Discard, nil))
	p := New(st, &fakeFetcher{notModified: true}, nil, Config{
		Tick: time.Hour, Concurrency: 1,
	}, lg)
	f := seedFeed(t, st)
	stranded, _, err := st.UpsertArticle(context.Background(), models.Article{
		FeedID: f.ID, GUID: "stranded", Title: "stranded",
		URL: "https://x.test/stranded", ContentText: "body", ContentHash: "h1",
	})
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		p.Run(ctx)
		close(done)
	}()

	var got string
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
		a, err := st.GetArticle(context.Background(), stranded.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got = a.SummaryModel; got != "" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done

	if got != "disabled" {
		t.Errorf("summary_model = %q, want %q", got, "disabled")
	}
}

// A new feed whose first fetch fails still has last_fetched stamped by the
// failure path, so last_fetched can't tell "never ingested" apart from
// "ingested before". The backlog gate must still apply on the first
// SUCCESSFUL ingest, or the whole upstream history lands in the reader.
func TestPoller_BacklogGateSurvivesFailedFirstFetch(t *testing.T) {
	fresh := time.Now().Add(-1 * time.Hour).UTC().Format(time.RFC1123)
	old := time.Now().Add(-3 * 24 * time.Hour).UTC().Format(time.RFC1123)
	body := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0"><channel><title>Gate</title><link>https://test.local/</link><description>x</description>
<item><title>Fresh</title><link>https://test.local/f</link><guid isPermaLink="false">gate-fresh</guid><pubDate>` + fresh + `</pubDate><description>f</description></item>
<item><title>Old</title><link>https://test.local/o</link><guid isPermaLink="false">gate-old</guid><pubDate>` + old + `</pubDate><description>o</description></item>
</channel></rss>`)
	ff := &fakeFetcher{fail: true}
	lg := slog.New(slog.NewTextHandler(io.Discard, nil))
	p := New(store.NewTest(t), ff, summarize.Noop{}, Config{
		Tick: time.Millisecond, Concurrency: 1, InitialBacklogHoursFallback: 48,
	}, lg)
	f := seedFeed(t, p.Store)

	if err := p.RefreshFeed(context.Background(), f.ID); err != nil {
		t.Fatal(err)
	}
	ff.fail, ff.body = false, body
	if err := p.RefreshFeed(context.Background(), f.ID); err != nil {
		t.Fatal(err)
	}
	if got := p.Metrics.NewArticlesTotal.Load(); got != 1 {
		t.Errorf("first successful ingest after a failed fetch: NewArticlesTotal=%d, want 1 (3-day-old item gated)", got)
	}
}

// The daily retention prune deletes articles whose published_at is past
// store.RetentionHours. If the upstream feed still carries such an item, the
// next poll must not re-insert it as new (re-summarize, re-filter, lose read
// state) only for it to be pruned again. Undated items are unaffected.
func TestPoller_SkipsEntriesPastRetention(t *testing.T) {
	fresh := time.Now().Add(-1 * time.Hour).UTC().Format(time.RFC1123)
	pruned := time.Now().Add(-time.Duration(store.RetentionHours+24) * time.Hour).UTC().Format(time.RFC1123)
	body := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0"><channel><title>Ret</title><link>https://test.local/</link><description>x</description>
<item><title>Fresh</title><link>https://test.local/f</link><guid isPermaLink="false">ret-fresh</guid><pubDate>` + fresh + `</pubDate><description>f</description></item>
<item><title>Pruned</title><link>https://test.local/p</link><guid isPermaLink="false">ret-pruned</guid><pubDate>` + pruned + `</pubDate><description>p</description></item>
<item><title>Undated</title><link>https://test.local/u</link><guid isPermaLink="false">ret-undated</guid><description>u</description></item>
</channel></rss>`)
	lg := slog.New(slog.NewTextHandler(io.Discard, nil))
	p := New(store.NewTest(t), &fakeFetcher{body: body}, summarize.Noop{}, Config{
		Tick: time.Millisecond, Concurrency: 1, InitialBacklogHoursFallback: 0, // gate off: retention alone must skip
	}, lg)
	f := seedFeed(t, p.Store)
	if err := p.RefreshFeed(context.Background(), f.ID); err != nil {
		t.Fatal(err)
	}
	if got := p.Metrics.NewArticlesTotal.Load(); got != 2 {
		t.Errorf("NewArticlesTotal=%d, want 2 (fresh + undated; past-retention item skipped)", got)
	}
}
