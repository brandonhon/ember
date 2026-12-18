package store

import (
	"context"
	"errors"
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

// A source id the caller can't see must not sweep its siblings: otherwise a
// user could probe foreign article ids and learn (by which of their own
// articles flip to read) what title or URL each one carries.
func TestMarkReadWithSiblings_IgnoresForeignSource(t *testing.T) {
	s := NewTest(t)
	ctx := context.Background()
	alice, _ := s.CreateUser(ctx, models.User{Username: "alice", PasswordHash: "h"})
	fa, _ := s.UpsertFeed(ctx, models.Feed{URL: "https://a.test/feed", Title: "A"})
	fb, _ := s.UpsertFeed(ctx, models.Feed{URL: "https://b.test/feed", Title: "B"})
	_, _ = s.Subscribe(ctx, models.Subscription{UserID: alice.ID, FeedID: fa.ID})
	const title = "Central bank raises interest rates again"
	own, _, _ := s.UpsertArticle(ctx, models.Article{
		FeedID: fa.ID, GUID: "own", Title: title, ContentHash: "own", PublishedAt: 1000,
	})
	foreign, _, _ := s.UpsertArticle(ctx, models.Article{
		FeedID: fb.ID, GUID: "foreign", Title: title, ContentHash: "foreign", PublishedAt: 1000,
	})
	if err := s.MarkReadWithSiblings(ctx, alice.ID, []int64{foreign.ID}); err != nil {
		t.Fatal(err)
	}
	st, err := s.GetState(ctx, alice.ID, own.ID)
	if err != nil {
		t.Fatal(err)
	}
	if st.IsRead {
		t.Error("own article flipped read via a foreign source id")
	}
}

// A user tag is deliberate curation like a star or board pin, so a tagged
// article must survive both the retention sweep and the admin Cleanup.
func TestPruneAndCleanup_KeepTaggedArticles(t *testing.T) {
	for _, tc := range []struct {
		name  string
		prune func(*Store) error
	}{
		{"PruneArticles", func(s *Store) error {
			_, err := s.PruneArticles(context.Background(), RetentionHours*time.Hour)
			return err
		}},
		{"Cleanup", func(s *Store) error {
			_, err := s.Cleanup(context.Background(), RetentionHours*time.Hour)
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := NewTest(t)
			now := time.Unix(1_700_000_000, 0)
			s.Now = func() time.Time { return now }
			ctx := context.Background()
			userID, feedID := seedUserAndFeed(t, s, "alice")
			old := now.Add(-10 * 24 * time.Hour).Unix()
			tagged, _, _ := s.UpsertArticle(ctx, mkArticle(feedID, "tagged", "Old tagged", "h1", old))
			plain, _, _ := s.UpsertArticle(ctx, mkArticle(feedID, "plain", "Old plain", "h2", old))
			if err := s.AddArticleTag(ctx, userID, tagged.ID, "keep"); err != nil {
				t.Fatal(err)
			}
			if err := tc.prune(s); err != nil {
				t.Fatal(err)
			}
			if _, err := s.GetArticle(ctx, tagged.ID); err != nil {
				t.Error("old tagged article must survive")
			}
			if _, err := s.GetArticle(ctx, plain.ID); err == nil {
				t.Error("old untagged article should be removed")
			}
		})
	}
}

// An empty patch writes nothing, but an unknown or foreign id is still not
// found — matching UpdateCategory / subscriptions.
func TestUpdateFilter_EmptyPatchUnknownIDNotFound(t *testing.T) {
	s := NewTest(t)
	ctx := context.Background()
	alice, _ := s.CreateUser(ctx, models.User{Username: "alice", PasswordHash: "h"})
	if err := s.UpdateFilter(ctx, alice.ID, 9999, UpdateFilterPatch{}); !errors.Is(err, ErrNotFound) {
		t.Errorf("empty patch on unknown id = %v, want ErrNotFound", err)
	}
}

// Tags are stored normalized ("ai"), so the ?tag= list filter must normalize
// its input the same way or ?tag=AI finds nothing.
func TestTagView_FilterIsNormalized(t *testing.T) {
	s := NewTest(t)
	ctx := context.Background()
	userID, feedID := seedUserAndFeed(t, s, "alice")
	a, _, _ := s.UpsertArticle(ctx, mkArticle(feedID, "g", "Tagged", "h", 1000))
	if err := s.AddArticleTag(ctx, userID, a.ID, "AI"); err != nil {
		t.Fatal(err)
	}
	q := ListArticlesQuery{Tag: " AI "}
	list, err := s.ListArticles(ctx, userID, q)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 {
		t.Errorf("?tag=AI list len = %d, want 1", len(list))
	}
	if n, _ := s.CountArticles(ctx, userID, q); n != 1 {
		t.Errorf("?tag=AI count = %d, want 1", n)
	}
}

// Stats must use the store's clock like every other store query, so "today"
// is the store's today.
func TestUserStatsSnapshot_UsesStoreClock(t *testing.T) {
	s := NewTest(t)
	now := time.Unix(1_700_000_000, 0)
	s.Now = func() time.Time { return now }
	ctx := context.Background()
	userID, feedID := seedUserAndFeed(t, s, "alice")
	a, _, _ := s.UpsertArticle(ctx, mkArticle(feedID, "g", "Read me", "h", now.Unix()))
	if err := s.SetRead(ctx, userID, []int64{a.ID}, true); err != nil {
		t.Fatal(err)
	}
	st, err := s.UserStatsSnapshot(ctx, userID)
	if err != nil {
		t.Fatal(err)
	}
	if st.ArticlesReadToday != 1 {
		t.Errorf("ArticlesReadToday = %d, want 1", st.ArticlesReadToday)
	}
}

// Equal bm25 ranks need a stable tiebreak or OFFSET paging can repeat or skip
// rows. Ties break newest-id first, matching the list views.
func TestSearch_TiesBreakByID(t *testing.T) {
	s := NewTest(t)
	ctx := context.Background()
	userID, feedID := seedUserAndFeed(t, s, "alice")
	var ids []int64
	for _, g := range []string{"g1", "g2", "g3", "g4"} {
		a, _, err := s.UpsertArticle(ctx, models.Article{
			FeedID: feedID, GUID: g, Title: "Identical tie headline", ContentText: "same body",
			ContentHash: g, PublishedAt: 1000,
		})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, a.ID)
	}
	var got []int64
	for off := 0; off < 4; off += 2 {
		hits, err := s.Search(ctx, userID, "identical", 2, 0, off)
		if err != nil {
			t.Fatal(err)
		}
		for _, h := range hits {
			got = append(got, h.ID)
		}
	}
	want := []int64{ids[3], ids[2], ids[1], ids[0]}
	if len(got) != len(want) {
		t.Fatalf("paged ids = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("paged ids = %v, want %v", got, want)
		}
	}
}
