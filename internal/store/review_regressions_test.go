package store

import (
	"context"
	"testing"
	"time"

	"github.com/brandonhon/ember/internal/models"
)

// Sharing the same article to a user twice (shares has no unique constraint)
// must not duplicate it in the shared view or inflate its count.
func TestSharedView_DuplicateShareListedOnce(t *testing.T) {
	s := NewTest(t)
	ctx := context.Background()
	alice, _ := s.CreateUser(ctx, models.User{Username: "alice", PasswordHash: "h"})
	bob, _ := s.CreateUser(ctx, models.User{Username: "bob", PasswordHash: "h"})
	f, _ := s.UpsertFeed(ctx, models.Feed{URL: "https://x.test/feed", Title: "X"})
	_, _ = s.Subscribe(ctx, models.Subscription{UserID: alice.ID, FeedID: f.ID})
	art, _, _ := s.UpsertArticle(ctx, models.Article{
		FeedID: f.ID, GUID: "g1", Title: "T", ContentHash: "h1", PublishedAt: 1000,
	})
	for i := 0; i < 2; i++ {
		if _, err := s.CreateShare(ctx, models.Share{ArticleID: art.ID, FromUser: alice.ID, ToUser: bob.ID}); err != nil {
			t.Fatal(err)
		}
	}
	list, err := s.ListArticles(ctx, bob.ID, ListArticlesQuery{View: "shared"})
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 {
		t.Errorf("shared list len = %d, want 1", len(list))
	}
	n, err := s.CountArticles(ctx, bob.ID, ListArticlesQuery{View: "shared"})
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("shared count = %d, want 1", n)
	}
}

// Titles too short to fingerprint keep an empty title_fingerprint after the
// backfill writes them, so they keep matching the batch predicate. With a
// full batch of them the loop must still terminate.
func TestBackfillClusters_TerminatesOnUnfingerprintableTitles(t *testing.T) {
	s := NewTest(t)
	ctx := context.Background()
	f, _ := s.UpsertFeed(ctx, models.Feed{URL: "https://x.test/feed", Title: "X"})
	for i, title := range []string{"Hi", "Re:", "a", "ok"} {
		if _, _, err := s.UpsertArticle(ctx, models.Article{
			FeedID: f.ID, GUID: title, Title: title, ContentHash: title, PublishedAt: int64(1000 + i),
		}); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	n, err := s.BackfillClusters(ctx, 2)
	if err != nil {
		t.Fatalf("backfill did not terminate: %v (rows=%d)", err, n)
	}
	if n != 4 {
		t.Errorf("rows = %d, want 4", n)
	}
}
