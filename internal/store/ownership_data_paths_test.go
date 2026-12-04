package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/brandonhon/ember/internal/models"
)

func TestReorderCategories_IgnoresForeignIDs(t *testing.T) {
	s := NewTest(t)
	ctx := context.Background()
	alice, _ := s.CreateUser(ctx, models.User{Username: "alice", PasswordHash: "h"})
	bob, _ := s.CreateUser(ctx, models.User{Username: "bob", PasswordHash: "h"})
	a1, _ := s.CreateCategory(ctx, models.Category{UserID: alice.ID, Name: "A1", Position: 0})
	a2, _ := s.CreateCategory(ctx, models.Category{UserID: alice.ID, Name: "A2", Position: 1})
	b1, _ := s.CreateCategory(ctx, models.Category{UserID: bob.ID, Name: "B1", Position: 7})

	if err := s.ReorderCategories(ctx, alice.ID, nil); err != nil {
		t.Fatalf("empty reorder: %v", err)
	}
	if err := s.ReorderCategories(ctx, alice.ID, []int64{b1.ID, a2.ID, a1.ID}); err != nil {
		t.Fatal(err)
	}
	pos := func(userID, id int64) int {
		c, err := s.GetCategory(ctx, userID, id)
		if err != nil {
			t.Fatal(err)
		}
		return c.Position
	}
	if p := pos(alice.ID, a2.ID); p != 1 {
		t.Errorf("A2 position = %d, want 1", p)
	}
	if p := pos(alice.ID, a1.ID); p != 2 {
		t.Errorf("A1 position = %d, want 2", p)
	}
	if p := pos(bob.ID, b1.ID); p != 7 {
		t.Errorf("bob's B1 position = %d, want 7 (untouched)", p)
	}
}

func TestReorderSubscriptions_IgnoresForeignIDs(t *testing.T) {
	s := NewTest(t)
	ctx := context.Background()
	alice, _ := s.CreateUser(ctx, models.User{Username: "alice", PasswordHash: "h"})
	bob, _ := s.CreateUser(ctx, models.User{Username: "bob", PasswordHash: "h"})
	f1, _ := s.UpsertFeed(ctx, models.Feed{URL: "https://1.test/feed", Title: "1"})
	f2, _ := s.UpsertFeed(ctx, models.Feed{URL: "https://2.test/feed", Title: "2"})
	sa1, _ := s.Subscribe(ctx, models.Subscription{UserID: alice.ID, FeedID: f1.ID})
	sa2, _ := s.Subscribe(ctx, models.Subscription{UserID: alice.ID, FeedID: f2.ID})
	sb, _ := s.Subscribe(ctx, models.Subscription{UserID: bob.ID, FeedID: f1.ID})
	before, _ := s.GetSubscriptionByID(ctx, bob.ID, sb.ID)

	if err := s.ReorderSubscriptions(ctx, alice.ID, nil); err != nil {
		t.Fatalf("empty reorder: %v", err)
	}
	if err := s.ReorderSubscriptions(ctx, alice.ID, []int64{sa2.ID, sb.ID, sa1.ID}); err != nil {
		t.Fatal(err)
	}
	got := func(userID, id int64) int {
		sub, err := s.GetSubscriptionByID(ctx, userID, id)
		if err != nil {
			t.Fatal(err)
		}
		return sub.Position
	}
	if p := got(alice.ID, sa2.ID); p != 0 {
		t.Errorf("sa2 position = %d, want 0", p)
	}
	if p := got(alice.ID, sa1.ID); p != 2 {
		t.Errorf("sa1 position = %d, want 2", p)
	}
	if p := got(bob.ID, sb.ID); p != before.Position {
		t.Errorf("bob's sub position = %d, want untouched %d", p, before.Position)
	}
}

// Siblings come only from feeds the caller subscribes to (and hasn't muted);
// an article the caller can't see is ErrNotFound.
func TestListClusterSiblings(t *testing.T) {
	s := NewTest(t)
	ctx := context.Background()
	alice, _ := s.CreateUser(ctx, models.User{Username: "alice", PasswordHash: "h"})
	bob, _ := s.CreateUser(ctx, models.User{Username: "bob", PasswordHash: "h"})
	fa, _ := s.UpsertFeed(ctx, models.Feed{URL: "https://a.test/feed", Title: "A"})
	fb, _ := s.UpsertFeed(ctx, models.Feed{URL: "https://b.test/feed", Title: "B"})
	fc, _ := s.UpsertFeed(ctx, models.Feed{URL: "https://c.test/feed", Title: "C"})
	_, _ = s.Subscribe(ctx, models.Subscription{UserID: alice.ID, FeedID: fa.ID})
	_, _ = s.Subscribe(ctx, models.Subscription{UserID: alice.ID, FeedID: fb.ID})
	_, _ = s.Subscribe(ctx, models.Subscription{UserID: bob.ID, FeedID: fc.ID})

	now := time.Now().Unix()
	mk := func(feedID int64, guid, cluster string) models.Article {
		a := mkArticle(feedID, guid, guid, guid, now)
		a.ClusterID = cluster
		stored, _, err := s.UpsertArticle(ctx, a)
		if err != nil {
			t.Fatal(err)
		}
		return stored
	}
	a := mk(fa.ID, "a", "c1")
	b := mk(fb.ID, "b", "c1")
	_ = mk(fc.ID, "c", "c1") // same story, but only bob subscribes
	lone := mk(fa.ID, "lone", "c2")
	_ = s.SetStarred(ctx, alice.ID, b.ID, true)

	sibs, err := s.ListClusterSiblings(ctx, alice.ID, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(sibs) != 1 || sibs[0].ArticleID != b.ID || sibs[0].FeedTitle != "B" || !sibs[0].IsStarred {
		t.Fatalf("siblings of a = %+v, want just b (starred, feed B)", sibs)
	}
	if sibs, err = s.ListClusterSiblings(ctx, alice.ID, lone.ID); err != nil || len(sibs) != 0 {
		t.Errorf("lone article siblings = %+v err=%v, want none", sibs, err)
	}
	if _, err := s.ListClusterSiblings(ctx, bob.ID, a.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("bob asks about alice's article: err=%v, want ErrNotFound", err)
	}
	if _, err := s.ListClusterSiblings(ctx, alice.ID, 9999); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing article: err=%v, want ErrNotFound", err)
	}
}

func TestUpdateArticleContent(t *testing.T) {
	s := NewTest(t)
	ctx := context.Background()
	_, feedID := seedUserAndFeed(t, s, "alice")
	a, _, _ := s.UpsertArticle(ctx, mkArticle(feedID, "g", "T", "h", time.Now().Unix()))
	if _, err := s.DB.ExecContext(ctx, `UPDATE articles SET cleaned_html = 'stale' WHERE id = ?`, a.ID); err != nil {
		t.Fatal(err)
	}

	if err := s.UpdateArticleContent(ctx, a.ID, "new text", "<p>new</p>", "https://x.test/i.png"); err != nil {
		t.Fatal(err)
	}
	var text, html, img, cleaned string
	if err := s.DB.QueryRowContext(ctx,
		`SELECT content_text, content_html, image_url, cleaned_html FROM articles WHERE id = ?`, a.ID).
		Scan(&text, &html, &img, &cleaned); err != nil {
		t.Fatal(err)
	}
	if text != "new text" || html != "<p>new</p>" || img != "https://x.test/i.png" || cleaned != "" {
		t.Errorf("after update: text=%q html=%q img=%q cleaned=%q", text, html, img, cleaned)
	}
	if err := s.UpdateArticleContent(ctx, 9999, "x", "x", ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing article: err=%v, want ErrNotFound", err)
	}
}

// MarkBoardRead touches only articles pinned to that board, only for the
// board's owner; a foreign board id is a no-op.
func TestMarkBoardRead_ScopedToBoardAndOwner(t *testing.T) {
	s := NewTest(t)
	ctx := context.Background()
	alice, feedID := seedUserAndFeed(t, s, "alice")
	bob, _ := s.CreateUser(ctx, models.User{Username: "bob", PasswordHash: "h"})
	_, _ = s.Subscribe(ctx, models.Subscription{UserID: bob.ID, FeedID: feedID})
	now := time.Now().Unix()
	pinned, _, _ := s.UpsertArticle(ctx, mkArticle(feedID, "p", "p", "p", now))
	other, _, _ := s.UpsertArticle(ctx, mkArticle(feedID, "o", "o", "o", now))
	board, _ := s.CreateBoard(ctx, models.Board{UserID: alice, Name: "B", Summarize: true})
	if err := s.AddArticleToBoard(ctx, alice, board.ID, pinned.ID); err != nil {
		t.Fatal(err)
	}

	if n, err := s.MarkBoardRead(ctx, bob.ID, board.ID); err != nil || n != 0 {
		t.Fatalf("bob marks alice's board: n=%d err=%v, want 0", n, err)
	}
	isRead := func(userID, articleID int64) bool {
		v, err := s.GetArticleForUser(ctx, userID, articleID)
		if err != nil {
			t.Fatal(err)
		}
		return v.IsRead
	}
	if isRead(bob.ID, pinned.ID) || isRead(alice, pinned.ID) {
		t.Fatal("foreign MarkBoardRead marked something read")
	}

	if n, err := s.MarkBoardRead(ctx, alice, board.ID); err != nil || n != 1 {
		t.Fatalf("alice marks her board: n=%d err=%v, want 1", n, err)
	}
	if !isRead(alice, pinned.ID) {
		t.Error("pinned article not read for alice")
	}
	if isRead(alice, other.ID) {
		t.Error("unpinned article marked read")
	}
	if isRead(bob.ID, pinned.ID) {
		t.Error("bob's state changed by alice's board mark-read")
	}
	if n, _ := s.MarkBoardRead(ctx, alice, board.ID); n != 0 {
		t.Errorf("second mark = %d, want 0 (already read)", n)
	}
}
