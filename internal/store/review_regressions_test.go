package store

import (
	"context"
	"testing"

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
