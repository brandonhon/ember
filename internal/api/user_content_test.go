package api

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/brandonhon/ember/internal/models"
	"github.com/brandonhon/ember/internal/store"
)

// seedSharedArticle subscribes both users to one feed and returns an article
// on it, so per-user state (boards, tags) can be checked for isolation.
func seedSharedArticle(t *testing.T, h *harness, userIDs ...int64) models.Article {
	t.Helper()
	ctx := context.Background()
	f, _ := h.store.UpsertFeed(ctx, models.Feed{URL: "https://x.test/feed", Title: "X"})
	for _, uid := range userIDs {
		if _, err := h.store.Subscribe(ctx, models.Subscription{UserID: uid, FeedID: f.ID}); err != nil {
			t.Fatal(err)
		}
	}
	a, _, err := h.store.UpsertArticle(ctx, models.Article{FeedID: f.ID, GUID: "g", Title: "g", ContentHash: "g", PublishedAt: time.Now().Unix()})
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestBoards_CreateRemoveDelete(t *testing.T) {
	h := newHarness(t)
	alice := h.seedUser(t, "alice", "p", false)
	bob := h.seedUser(t, "bob", "p", false)
	ac := h.login(t, "alice", "p")
	bc := h.login(t, "bob", "p")
	ctx := context.Background()
	art := seedSharedArticle(t, h, alice.ID, bob.ID)

	if code := post(t, ac, h.srv.URL+"/api/boards", map[string]string{"name": ""}, nil); code != http.StatusBadRequest {
		t.Errorf("empty name = %d, want 400", code)
	}
	var created struct {
		Data models.Board `json:"data"`
	}
	if code := post(t, ac, h.srv.URL+"/api/boards", map[string]string{"name": "Reading"}, &created); code != http.StatusCreated {
		t.Fatalf("create board = %d", code)
	}
	b := created.Data
	if b.ID == 0 || b.Name != "Reading" || b.UserID != alice.ID {
		t.Fatalf("created = %+v", b)
	}
	if err := h.store.AddArticleToBoard(ctx, alice.ID, b.ID, art.ID); err != nil {
		t.Fatal(err)
	}
	pinned := func() int {
		var n int
		_ = h.store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM board_articles WHERE board_id = ?`, b.ID).Scan(&n)
		return n
	}

	removeURL := fmt.Sprintf("%s/api/boards/%d/articles/%d", h.srv.URL, b.ID, art.ID)
	if code := del(t, bc, removeURL); code != http.StatusNotFound {
		t.Errorf("bob unpin from alice's board = %d, want 404", code)
	}
	if pinned() != 1 {
		t.Fatal("foreign unpin removed the article")
	}
	if code := del(t, ac, fmt.Sprintf("%s/api/boards/%d/articles/x", h.srv.URL, b.ID)); code != http.StatusBadRequest {
		t.Errorf("bad article id = %d, want 400", code)
	}
	if code := del(t, ac, removeURL); code != http.StatusOK {
		t.Fatalf("unpin = %d", code)
	}
	if pinned() != 0 {
		t.Fatal("article still pinned")
	}
	if code := del(t, ac, removeURL); code != http.StatusNotFound {
		t.Errorf("unpin again = %d, want 404", code)
	}

	boardURL := fmt.Sprintf("%s/api/boards/%d", h.srv.URL, b.ID)
	if code := del(t, bc, boardURL); code != http.StatusNotFound {
		t.Errorf("bob delete alice's board = %d, want 404", code)
	}
	if _, err := h.store.GetBoard(ctx, alice.ID, b.ID); err != nil {
		t.Fatalf("board gone after foreign delete: %v", err)
	}
	if code := del(t, ac, boardURL); code != http.StatusOK {
		t.Fatalf("delete board = %d", code)
	}
	if _, err := h.store.GetBoard(ctx, alice.ID, b.ID); err == nil {
		t.Error("board still exists after delete")
	}
}

func TestTags_ListRemoveAndUserTags(t *testing.T) {
	h := newHarness(t)
	alice := h.seedUser(t, "alice", "p", false)
	bob := h.seedUser(t, "bob", "p", false)
	h.seedUser(t, "carol", "p", false) // not subscribed
	ac := h.login(t, "alice", "p")
	bc := h.login(t, "bob", "p")
	cc := h.login(t, "carol", "p")
	ctx := context.Background()
	art := seedSharedArticle(t, h, alice.ID, bob.ID)

	_ = h.store.AddArticleTag(ctx, alice.ID, art.ID, "Go")
	_ = h.store.AddArticleTag(ctx, alice.ID, art.ID, "news")
	_ = h.store.AddArticleTag(ctx, bob.ID, art.ID, "go")

	tagsURL := fmt.Sprintf("%s/api/articles/%d/tags", h.srv.URL, art.ID)
	var tags struct {
		Data []string `json:"data"`
	}
	if code := get(t, ac, tagsURL, &tags); code != http.StatusOK {
		t.Fatalf("alice list tags = %d", code)
	}
	if strings.Join(tags.Data, ",") != "go,news" {
		t.Errorf("alice tags = %v, want [go news]", tags.Data)
	}
	if code := get(t, cc, tagsURL, nil); code != http.StatusNotFound {
		t.Errorf("non-subscriber list tags = %d, want 404", code)
	}
	tags.Data = nil
	if code := get(t, ac, fmt.Sprintf("%s/api/articles/%d/tags", h.srv.URL, art.ID+100), &tags); code != http.StatusNotFound {
		t.Errorf("missing article = %d, want 404", code)
	}

	// Remove: tag param required; bob's remove only touches bob's tag.
	if code := del(t, ac, tagsURL); code != http.StatusBadRequest {
		t.Errorf("remove without tag = %d, want 400", code)
	}
	var after struct {
		Data []string `json:"data"`
	}
	if code := delJSON(t, bc, tagsURL+"?tag=GO", &after); code != http.StatusOK {
		t.Fatalf("bob remove = %d", code)
	}
	if len(after.Data) != 0 {
		t.Errorf("bob tags after remove = %v, want none", after.Data)
	}
	if code := delJSON(t, ac, tagsURL+"?tag=news", &after); code != http.StatusOK {
		t.Fatalf("alice remove = %d", code)
	}
	if strings.Join(after.Data, ",") != "go" {
		t.Errorf("alice tags after removing news = %v, want [go] (bob's removal must not touch hers)", after.Data)
	}
	if code := del(t, cc, tagsURL+"?tag=go"); code != http.StatusNotFound {
		t.Errorf("non-subscriber remove = %d, want 404", code)
	}

	var user struct {
		Data []store.TagWithCount `json:"data"`
	}
	if code := get(t, ac, h.srv.URL+"/api/tags", &user); code != http.StatusOK {
		t.Fatalf("user tags = %d", code)
	}
	if len(user.Data) != 1 || user.Data[0] != (store.TagWithCount{Tag: "go", Count: 1}) {
		t.Errorf("alice user tags = %+v", user.Data)
	}
	user.Data = nil
	get(t, bc, h.srv.URL+"/api/tags", &user)
	if len(user.Data) != 0 {
		t.Errorf("bob user tags = %+v, want none", user.Data)
	}
}

func TestSavedSearches_CRUDScopedToOwner(t *testing.T) {
	h := newHarness(t)
	alice := h.seedUser(t, "alice", "p", false)
	h.seedUser(t, "bob", "p", false)
	ac := h.login(t, "alice", "p")
	bc := h.login(t, "bob", "p")
	ctx := context.Background()
	url := h.srv.URL + "/api/saved-searches"

	if code := post(t, ac, url, map[string]string{"name": " ", "query": "go"}, nil); code != http.StatusBadRequest {
		t.Errorf("blank name = %d, want 400", code)
	}
	var created struct {
		Data models.SavedSearch `json:"data"`
	}
	if code := post(t, ac, url, map[string]string{"name": "  Go  ", "query": " golang "}, &created); code != http.StatusCreated {
		t.Fatalf("create = %d", code)
	}
	if created.Data.Name != "Go" || created.Data.Query != "golang" || created.Data.UserID != alice.ID {
		t.Errorf("created = %+v, want trimmed and owned by alice", created.Data)
	}
	if code := post(t, ac, url, map[string]string{"name": "Go", "query": "other"}, nil); code != http.StatusConflict {
		t.Errorf("duplicate name = %d, want 409", code)
	}
	// Same name is fine for a different user.
	if code := post(t, bc, url, map[string]string{"name": "Go", "query": "x"}, nil); code != http.StatusCreated {
		t.Errorf("bob same name = %d, want 201", code)
	}

	var list struct {
		Data []models.SavedSearch `json:"data"`
	}
	if code := get(t, ac, url, &list); code != http.StatusOK || len(list.Data) != 1 || list.Data[0].ID != created.Data.ID {
		t.Fatalf("alice list = %d %+v", code, list.Data)
	}

	one := fmt.Sprintf("%s/%d", url, created.Data.ID)
	if code := del(t, bc, one); code != http.StatusNotFound {
		t.Errorf("bob delete alice's search = %d, want 404", code)
	}
	if ss, _ := h.store.ListSavedSearches(ctx, alice.ID); len(ss) != 1 {
		t.Fatalf("alice searches after foreign delete: %+v", ss)
	}
	if code := del(t, ac, one); code != http.StatusOK {
		t.Fatalf("delete = %d", code)
	}
	if ss, _ := h.store.ListSavedSearches(ctx, alice.ID); len(ss) != 0 {
		t.Errorf("alice searches after delete: %+v", ss)
	}
}

func TestPreviewFilter(t *testing.T) {
	h := newHarness(t)
	alice := h.seedUser(t, "alice", "p", false)
	h.seedUser(t, "bob", "p", false)
	ac := h.login(t, "alice", "p")
	bc := h.login(t, "bob", "p")
	ctx := context.Background()

	f, _ := h.store.UpsertFeed(ctx, models.Feed{URL: "https://x.test/feed", Title: "X"})
	_, _ = h.store.Subscribe(ctx, models.Subscription{UserID: alice.ID, FeedID: f.ID})
	now := time.Now()
	for _, a := range []struct {
		guid, title string
		age         time.Duration
	}{
		{"1", "Golang release", time.Hour},
		{"2", "Golang tips", 3 * 24 * time.Hour},
		{"3", "Golang history", 20 * 24 * time.Hour},
		{"4", "Rust news", time.Hour},
	} {
		_, _, _ = h.store.UpsertArticle(ctx, models.Article{FeedID: f.ID, GUID: a.guid, Title: a.title, ContentHash: a.guid, PublishedAt: now.Add(-a.age).Unix()})
	}
	match := `{"field":"title","op":"contains","value":"golang"}`
	preview := func(c *http.Client, body map[string]any) (int, int) {
		var got struct {
			Data struct {
				Count int `json:"count"`
			} `json:"data"`
		}
		code := post(t, c, h.srv.URL+"/api/filters/preview", body, &got)
		return code, got.Data.Count
	}

	if code, n := preview(ac, map[string]any{"match_json": match}); code != http.StatusOK || n != 2 {
		t.Errorf("default window = %d/%d, want 200/2", code, n)
	}
	if code, n := preview(ac, map[string]any{"match_json": match, "since_days": 30}); code != http.StatusOK || n != 3 {
		t.Errorf("30-day window = %d/%d, want 200/3", code, n)
	}
	if code, n := preview(ac, map[string]any{"match_json": match, "since_days": 365}); code != http.StatusOK || n != 3 {
		t.Errorf("window capped at 30 = %d/%d, want 200/3", code, n)
	}
	if code, n := preview(bc, map[string]any{"match_json": match, "since_days": 30}); code != http.StatusOK || n != 0 {
		t.Errorf("bob (not subscribed) = %d/%d, want 200/0", code, n)
	}
	if code, _ := preview(ac, map[string]any{"match_json": `{"field":"nope"`}); code != http.StatusBadRequest {
		t.Errorf("bad match_json = %d, want 400", code)
	}
}

func TestUpdateSettings(t *testing.T) {
	h := newHarness(t)
	alice := h.seedUser(t, "alice", "p", false)
	bob := h.seedUser(t, "bob", "p", false)
	ac := h.login(t, "alice", "p")
	ctx := context.Background()
	settingsOf := func(id int64) string {
		u, err := h.store.GetUser(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return u.SettingsJSON
	}
	bobBefore := settingsOf(bob.ID)
	url := h.srv.URL + "/api/me/settings"

	if code := patch(t, ac, url, map[string]string{"settings_json": `{"theme":"dark"}`}, nil); code != http.StatusOK {
		t.Fatalf("set settings = %d", code)
	}
	if got := settingsOf(alice.ID); got != `{"theme":"dark"}` {
		t.Errorf("stored = %q", got)
	}
	if got := settingsOf(bob.ID); got != bobBefore {
		t.Errorf("bob's settings changed: %q", got)
	}

	for name, body := range map[string]string{
		"invalid JSON": `{"theme":`,
		"too large":    `{"x":"` + strings.Repeat("a", maxSettingsJSON) + `"}`,
	} {
		if code := patch(t, ac, url, map[string]string{"settings_json": body}, nil); code != http.StatusBadRequest {
			t.Errorf("%s = %d, want 400", name, code)
		}
	}
	if got := settingsOf(alice.ID); got != `{"theme":"dark"}` {
		t.Errorf("rejected update changed settings: %q", got)
	}

	if code := patch(t, ac, url, map[string]string{"settings_json": ""}, nil); code != http.StatusOK {
		t.Fatalf("clear settings = %d", code)
	}
	if got := settingsOf(alice.ID); got != "{}" {
		t.Errorf("cleared settings = %q, want {}", got)
	}
}
