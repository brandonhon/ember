package api

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/brandonhon/ember/internal/models"
	"github.com/brandonhon/ember/internal/poller"
	"github.com/brandonhon/ember/internal/store"
	"github.com/brandonhon/ember/internal/summarize"
)

func TestReorderCategoriesAndFeeds_IgnoreForeignIDs(t *testing.T) {
	h := newHarness(t)
	alice := h.seedUser(t, "alice", "p", false)
	bob := h.seedUser(t, "bob", "p", false)
	ac := h.login(t, "alice", "p")
	ctx := context.Background()

	a1, _ := h.store.CreateCategory(ctx, models.Category{UserID: alice.ID, Name: "A1", Position: 0})
	a2, _ := h.store.CreateCategory(ctx, models.Category{UserID: alice.ID, Name: "A2", Position: 1})
	b1, _ := h.store.CreateCategory(ctx, models.Category{UserID: bob.ID, Name: "B1", Position: 5})

	if code := post(t, ac, h.srv.URL+"/api/categories/reorder", map[string]any{"ids": []int64{b1.ID, a2.ID, a1.ID}}, nil); code != http.StatusOK {
		t.Fatalf("reorder categories = %d", code)
	}
	if c, _ := h.store.GetCategory(ctx, alice.ID, a2.ID); c.Position != 1 {
		t.Errorf("A2 position = %d, want 1", c.Position)
	}
	if c, _ := h.store.GetCategory(ctx, alice.ID, a1.ID); c.Position != 2 {
		t.Errorf("A1 position = %d, want 2", c.Position)
	}
	if c, _ := h.store.GetCategory(ctx, bob.ID, b1.ID); c.Position != 5 {
		t.Errorf("bob's B1 position = %d, want 5 (untouched)", c.Position)
	}

	f1, _ := h.store.UpsertFeed(ctx, models.Feed{URL: "https://1.test/feed", Title: "1"})
	f2, _ := h.store.UpsertFeed(ctx, models.Feed{URL: "https://2.test/feed", Title: "2"})
	sa1, _ := h.store.Subscribe(ctx, models.Subscription{UserID: alice.ID, FeedID: f1.ID})
	sa2, _ := h.store.Subscribe(ctx, models.Subscription{UserID: alice.ID, FeedID: f2.ID})
	sb, _ := h.store.Subscribe(ctx, models.Subscription{UserID: bob.ID, FeedID: f1.ID})
	bobBefore, _ := h.store.GetSubscriptionByID(ctx, bob.ID, sb.ID)

	if code := post(t, ac, h.srv.URL+"/api/feeds/reorder", map[string]any{"ids": []int64{sa2.ID, sb.ID, sa1.ID}}, nil); code != http.StatusOK {
		t.Fatalf("reorder feeds = %d", code)
	}
	if s, _ := h.store.GetSubscriptionByID(ctx, alice.ID, sa2.ID); s.Position != 0 {
		t.Errorf("sa2 position = %d, want 0", s.Position)
	}
	if s, _ := h.store.GetSubscriptionByID(ctx, alice.ID, sa1.ID); s.Position != 2 {
		t.Errorf("sa1 position = %d, want 2", s.Position)
	}
	if s, _ := h.store.GetSubscriptionByID(ctx, bob.ID, sb.ID); s.Position != bobBefore.Position {
		t.Errorf("bob's sub position = %d, want untouched %d", s.Position, bobBefore.Position)
	}

	if code := post(t, ac, h.srv.URL+"/api/feeds/reorder", "not an object", nil); code != http.StatusBadRequest {
		t.Errorf("malformed reorder body = %d, want 400", code)
	}
}

func TestGetArticleCluster(t *testing.T) {
	h := newHarness(t)
	alice := h.seedUser(t, "alice", "p", false)
	h.seedUser(t, "bob", "p", false)
	ac := h.login(t, "alice", "p")
	bc := h.login(t, "bob", "p")
	ctx := context.Background()

	fa, _ := h.store.UpsertFeed(ctx, models.Feed{URL: "https://a.test/feed", Title: "A"})
	fb, _ := h.store.UpsertFeed(ctx, models.Feed{URL: "https://b.test/feed", Title: "B"})
	_, _ = h.store.Subscribe(ctx, models.Subscription{UserID: alice.ID, FeedID: fa.ID})
	_, _ = h.store.Subscribe(ctx, models.Subscription{UserID: alice.ID, FeedID: fb.ID})
	now := time.Now().Unix()
	a, _, _ := h.store.UpsertArticle(ctx, models.Article{FeedID: fa.ID, GUID: "a", Title: "a", ContentHash: "a", ClusterID: "c1", PublishedAt: now})
	b, _, _ := h.store.UpsertArticle(ctx, models.Article{FeedID: fb.ID, GUID: "b", Title: "b", ContentHash: "b", ClusterID: "c1", PublishedAt: now})

	var got struct {
		Data struct {
			Siblings []store.ClusterSibling `json:"siblings"`
		} `json:"data"`
	}
	url := fmt.Sprintf("%s/api/articles/%d/cluster", h.srv.URL, a.ID)
	if code := get(t, ac, url, &got); code != http.StatusOK {
		t.Fatalf("cluster = %d", code)
	}
	if len(got.Data.Siblings) != 1 || got.Data.Siblings[0].ArticleID != b.ID {
		t.Errorf("siblings = %+v, want [%d]", got.Data.Siblings, b.ID)
	}
	if code := get(t, bc, url, nil); code != http.StatusNotFound {
		t.Errorf("bob cluster of alice's article = %d, want 404", code)
	}
	if code := get(t, ac, h.srv.URL+"/api/articles/x/cluster", nil); code != http.StatusBadRequest {
		t.Errorf("bad id = %d, want 400", code)
	}
}

// withRealPoller swaps the fake poller for a real one so re-extract runs the
// readability pass end to end. AllowPrivateURLs lets it reach httptest.
func withRealPoller(d *Dependencies) {
	d.Poller = poller.New(d.Store, nil, summarize.Noop{}, poller.Config{AllowPrivateURLs: true},
		slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func TestReExtractArticle(t *testing.T) {
	longBody := strings.Repeat("The quick brown fox jumps over the lazy dog. ", 80)
	page := `<!doctype html><html><head><title>Long</title></head><body><article><h1>Long</h1>` +
		`<p onclick="steal()">` + longBody + `</p><script>alert(1)</script></article></body></html>`
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, page)
	}))
	t.Cleanup(site.Close)

	h := newHarnessWith(t, withRealPoller)
	alice := h.seedUser(t, "alice", "p", false)
	h.seedUser(t, "bob", "p", false)
	ac := h.login(t, "alice", "p")
	bc := h.login(t, "bob", "p")
	ctx := context.Background()

	f, _ := h.store.UpsertFeed(ctx, models.Feed{URL: "https://x.test/feed", Title: "X"})
	_, _ = h.store.Subscribe(ctx, models.Subscription{UserID: alice.ID, FeedID: f.ID})
	art, _, _ := h.store.UpsertArticle(ctx, models.Article{
		FeedID: f.ID, GUID: "g", Title: "T", URL: site.URL + "/post",
		ContentText: "short excerpt", ContentHash: "h", PublishedAt: time.Now().Unix(),
	})
	url := fmt.Sprintf("%s/api/articles/%d/extract", h.srv.URL, art.ID)

	if code := post(t, bc, url, nil, nil); code != http.StatusNotFound {
		t.Errorf("bob re-extract alice's article = %d, want 404", code)
	}
	if a, _ := h.store.GetArticle(ctx, art.ID); a.ContentText != "short excerpt" {
		t.Fatalf("content changed by a foreign re-extract: %q", a.ContentText)
	}

	var got struct {
		Data models.ArticleView `json:"data"`
		Meta struct {
			Status string `json:"status"`
		} `json:"meta"`
	}
	if code := post(t, ac, url, nil, &got); code != http.StatusOK {
		t.Fatalf("re-extract = %d", code)
	}
	if got.Meta.Status != "ok" || !strings.Contains(got.Data.ContentText, "quick brown fox") {
		t.Errorf("re-extract response status=%q text=%.60q", got.Meta.Status, got.Data.ContentText)
	}
	stored, _ := h.store.GetArticle(ctx, art.ID)
	if !strings.Contains(stored.ContentHTML, "quick brown fox") {
		t.Errorf("stored html missing extracted body: %.120q", stored.ContentHTML)
	}
	if strings.Contains(stored.ContentHTML, "<script") || strings.Contains(stored.ContentHTML, "onclick") {
		t.Errorf("stored html not sanitized: %q", stored.ContentHTML)
	}

	// Same page again: nothing better to store.
	var again struct {
		Data struct {
			Status string `json:"status"`
		} `json:"data"`
	}
	if code := post(t, ac, url, nil, &again); code != http.StatusOK || again.Data.Status != "no_change" {
		t.Errorf("second re-extract = %d %q, want 200 no_change", code, again.Data.Status)
	}
}

func TestMarkAllRead_BoardScope(t *testing.T) {
	h := newHarness(t)
	alice := h.seedUser(t, "alice", "p", false)
	bob := h.seedUser(t, "bob", "p", false)
	ac := h.login(t, "alice", "p")
	bc := h.login(t, "bob", "p")
	ctx := context.Background()

	f, _ := h.store.UpsertFeed(ctx, models.Feed{URL: "https://x.test/feed", Title: "X"})
	_, _ = h.store.Subscribe(ctx, models.Subscription{UserID: alice.ID, FeedID: f.ID})
	_, _ = h.store.Subscribe(ctx, models.Subscription{UserID: bob.ID, FeedID: f.ID})
	now := time.Now().Unix()
	pinned, _, _ := h.store.UpsertArticle(ctx, models.Article{FeedID: f.ID, GUID: "p", Title: "p", ContentHash: "p", PublishedAt: now})
	other, _, _ := h.store.UpsertArticle(ctx, models.Article{FeedID: f.ID, GUID: "o", Title: "o", ContentHash: "o", PublishedAt: now})
	board, _ := h.store.CreateBoard(ctx, models.Board{UserID: alice.ID, Name: "B"})
	_ = h.store.AddArticleToBoard(ctx, alice.ID, board.ID, pinned.ID)

	if code := post(t, bc, h.srv.URL+"/api/articles/mark-all-read", map[string]any{"board_id": board.ID}, nil); code != http.StatusNotFound {
		t.Errorf("bob marks alice's board = %d, want 404", code)
	}
	var got struct {
		Data struct {
			Count int64 `json:"count"`
		} `json:"data"`
	}
	if code := post(t, ac, h.srv.URL+"/api/articles/mark-all-read", map[string]any{"board_id": board.ID}, &got); code != http.StatusOK {
		t.Fatalf("mark board read = %d", code)
	}
	if got.Data.Count != 1 {
		t.Errorf("count = %d, want 1", got.Data.Count)
	}
	read := func(uid, aid int64) bool {
		v, _ := h.store.GetArticleForUser(ctx, uid, aid)
		return v.IsRead
	}
	if !read(alice.ID, pinned.ID) || read(alice.ID, other.ID) || read(bob.ID, pinned.ID) {
		t.Errorf("state after board mark: alice pinned=%v other=%v, bob pinned=%v; want true/false/false",
			read(alice.ID, pinned.ID), read(alice.ID, other.ID), read(bob.ID, pinned.ID))
	}
}

func TestMarkShareSeen_RecipientOnly(t *testing.T) {
	h := newHarness(t)
	alice := h.seedUser(t, "alice", "p", false)
	bob := h.seedUser(t, "bob", "p", false)
	h.seedUser(t, "carol", "p", false)
	ac := h.login(t, "alice", "p")
	bc := h.login(t, "bob", "p")
	cc := h.login(t, "carol", "p")
	ctx := context.Background()

	f, _ := h.store.UpsertFeed(ctx, models.Feed{URL: "https://x.test/feed", Title: "X"})
	_, _ = h.store.Subscribe(ctx, models.Subscription{UserID: alice.ID, FeedID: f.ID})
	art, _, _ := h.store.UpsertArticle(ctx, models.Article{FeedID: f.ID, GUID: "g", Title: "g", ContentHash: "g", PublishedAt: time.Now().Unix()})
	sh, err := h.store.CreateShare(ctx, models.Share{ArticleID: art.ID, FromUser: alice.ID, ToUser: bob.ID})
	if err != nil {
		t.Fatal(err)
	}
	url := fmt.Sprintf("%s/api/shares/%d/seen", h.srv.URL, sh.ID)
	seen := func() bool {
		in, _ := h.store.Inbox(ctx, bob.ID, false, 10)
		return len(in) == 1 && in[0].Seen
	}

	for name, c := range map[string]*http.Client{"sender": ac, "stranger": cc} {
		if code := post(t, c, url, nil, nil); code != http.StatusNotFound {
			t.Errorf("%s marks share seen = %d, want 404", name, code)
		}
	}
	if seen() {
		t.Fatal("share marked seen by a non-recipient")
	}
	if code := post(t, bc, url, nil, nil); code != http.StatusOK {
		t.Fatalf("recipient mark seen = %d", code)
	}
	if !seen() {
		t.Error("share not seen after recipient marked it")
	}
	if code := post(t, bc, h.srv.URL+"/api/shares/abc/seen", nil, nil); code != http.StatusBadRequest {
		t.Errorf("bad id = %d, want 400", code)
	}
}
