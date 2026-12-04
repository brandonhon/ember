package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/brandonhon/ember/internal/models"
)

// feverPost posts a Fever request and returns the decoded response.
func feverPost(t *testing.T, h *harness, query, form string) map[string]any {
	t.Helper()
	jar, _ := newJar()
	resp, err := h.newClient(jar).Post(h.srv.URL+"/fever?"+query,
		"application/x-www-form-urlencoded", strings.NewReader(form))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("fever %s = %d", query, resp.StatusCode)
	}
	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

// Fever clients mark a whole feed or group read with
// mark=feed|group&as=read&id=X&before=TS. Those must actually mark the
// articles (bounded by before), not silently no-op.
func TestFever_MarkFeedAndGroupRead(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	u := h.seedUser(t, "alice", "p", false)
	const key = "deadbeef0000feed0000cafe0000beef0000deadbeef0000cafefeedface0000"
	if err := h.store.SetFeverToken(ctx, u.ID, key); err != nil {
		t.Fatal(err)
	}
	cat, err := h.store.CreateCategory(ctx, models.Category{UserID: u.ID, Name: "Tech"})
	if err != nil {
		t.Fatal(err)
	}
	fa, _ := h.store.UpsertFeed(ctx, models.Feed{URL: "https://a.test/feed", Title: "A"})
	fb, _ := h.store.UpsertFeed(ctx, models.Feed{URL: "https://b.test/feed", Title: "B"})
	if _, err := h.store.Subscribe(ctx, models.Subscription{UserID: u.ID, FeedID: fa.ID, CategoryID: &cat.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.store.Subscribe(ctx, models.Subscription{UserID: u.ID, FeedID: fb.ID}); err != nil {
		t.Fatal(err)
	}
	mk := func(feedID int64, guid string, pub int64) int64 {
		a, _, err := h.store.UpsertArticle(ctx, models.Article{
			FeedID: feedID, GUID: guid, Title: "Distinct headline " + guid, ContentHash: guid, PublishedAt: pub,
		})
		if err != nil {
			t.Fatal(err)
		}
		return a.ID
	}
	mk(fa.ID, "a1", 1000)
	a2 := mk(fa.ID, "a2", 3000)
	b1 := mk(fb.ID, "b1", 1000)

	unread := func() string {
		return feverPost(t, h, "unread_item_ids", "api_key="+key)["unread_item_ids"].(string)
	}
	itoa := func(n int64) string { return strconv.FormatInt(n, 10) }

	feverPost(t, h, "", "api_key="+key+"&mark=feed&as=read&id="+itoa(fa.ID)+"&before=2000")
	if got, want := unread(), itoa(a2)+","+itoa(b1); got != want {
		t.Fatalf("after mark=feed: unread = %q, want %q", got, want)
	}
	feverPost(t, h, "", "api_key="+key+"&mark=group&as=read&id="+itoa(cat.ID)+"&before=5000")
	if got, want := unread(), itoa(b1); got != want {
		t.Fatalf("after mark=group: unread = %q, want %q", got, want)
	}
	feverPost(t, h, "", "api_key="+key+"&mark=group&as=read&id=0&before=5000")
	if got := unread(); got != "" {
		t.Fatalf("after mark=group id=0: unread = %q, want empty", got)
	}
}
