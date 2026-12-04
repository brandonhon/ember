package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/brandonhon/ember/internal/models"
)

func TestFeeds_UpsertDedupByURL(t *testing.T) {
	s := NewTest(t)
	ctx := context.Background()
	f1, err := s.UpsertFeed(ctx, models.Feed{URL: "https://x.test/feed", Title: "First"})
	if err != nil {
		t.Fatal(err)
	}
	if f1.ID == 0 {
		t.Fatal("no id assigned")
	}
	f2, err := s.UpsertFeed(ctx, models.Feed{URL: "https://x.test/feed", Title: "Second"})
	if err != nil {
		t.Fatal(err)
	}
	if f2.ID != f1.ID {
		t.Errorf("upsert should reuse row, got %d != %d", f2.ID, f1.ID)
	}
	// Existing title preserved (we don't overwrite via upsert).
	if f2.Title != "First" {
		t.Errorf("title = %q, want First", f2.Title)
	}
}

func TestFeeds_SubscriptionPerUser(t *testing.T) {
	s := NewTest(t)
	ctx := context.Background()
	a, _ := s.CreateUser(ctx, models.User{Username: "a", PasswordHash: "h"})
	b, _ := s.CreateUser(ctx, models.User{Username: "b", PasswordHash: "h"})
	f, _ := s.UpsertFeed(ctx, models.Feed{URL: "https://x.test/feed", Title: "X"})

	subA, err := s.Subscribe(ctx, models.Subscription{UserID: a.ID, FeedID: f.ID})
	if err != nil {
		t.Fatal(err)
	}
	subB, err := s.Subscribe(ctx, models.Subscription{UserID: b.ID, FeedID: f.ID})
	if err != nil {
		t.Fatal(err)
	}
	if subA.ID == subB.ID {
		t.Error("each user should get its own subscription row")
	}

	// Subscribing again is idempotent.
	subAagain, _ := s.Subscribe(ctx, models.Subscription{UserID: a.ID, FeedID: f.ID})
	if subAagain.ID != subA.ID {
		t.Errorf("idempotent re-subscribe should return same row")
	}

	// Each user sees only their own feed list.
	listA, _ := s.ListFeedsForUser(ctx, a.ID, 0, false, 0)
	if len(listA) != 1 || listA[0].SubscriptionID != subA.ID {
		t.Errorf("A's list wrong: %+v", listA)
	}
	listB, _ := s.ListFeedsForUser(ctx, b.ID, 0, false, 0)
	if len(listB) != 1 || listB[0].SubscriptionID != subB.ID {
		t.Errorf("B's list wrong: %+v", listB)
	}
}

// TestListFeedsForUser_UnreadCountsIncludeUnsummarized locks in that the
// sidebar's per-feed unread count (which the SPA also aggregates into the
// per-category and "All Unread" totals) reflects every unread article,
// including those the summarizer hasn't touched yet. Pairs with the parallel
// fix to the Fresh-view query in PR #45.
func TestListFeedsForUser_UnreadCountsIncludeUnsummarized(t *testing.T) {
	s := NewTest(t)
	ctx := context.Background()
	u, _ := s.CreateUser(ctx, models.User{Username: "u", PasswordHash: "h"})
	f, _ := s.UpsertFeed(ctx, models.Feed{URL: "https://x.test/feed", Title: "X"})
	_, _ = s.Subscribe(ctx, models.Subscription{UserID: u.ID, FeedID: f.ID})

	// Three articles: one finalized by the summarizer, one stamped 'disabled'
	// (EMBER_DISABLE_SUMMARIES path), one not yet touched. All three are unread.
	a1, _, _ := s.UpsertArticle(ctx, mkArticle(f.ID, "a1", "summarized", "h1", 1000))
	if err := s.UpdateSummary(ctx, a1.ID, "bullet", "qwen2.5:0.5b"); err != nil {
		t.Fatal(err)
	}
	a2, _, _ := s.UpsertArticle(ctx, mkArticle(f.ID, "a2", "disabled", "h2", 1500))
	if err := s.UpdateSummary(ctx, a2.ID, "", "disabled"); err != nil {
		t.Fatal(err)
	}
	_, _, _ = s.UpsertArticle(ctx, mkArticle(f.ID, "a3", "pending", "h3", 2000))

	list, err := s.ListFeedsForUser(ctx, u.ID, 0, false, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 {
		t.Fatalf("expected 1 feed, got %d", len(list))
	}
	if list[0].Unread != 3 {
		t.Errorf("unread should include un-summarized articles: got %d, want 3", list[0].Unread)
	}
}

// TestListFeedsForUser_UnreadExcludesMuted locks in that the per-feed unread
// count returned for a muted subscription is zero. The client sums these into
// the "All Unread" badge, so unread items on a feed the user has explicitly
// muted should not inflate that count.
func TestListFeedsForUser_UnreadExcludesMuted(t *testing.T) {
	s := NewTest(t)
	ctx := context.Background()
	u, _ := s.CreateUser(ctx, models.User{Username: "u", PasswordHash: "h"})
	loud, _ := s.UpsertFeed(ctx, models.Feed{URL: "https://loud.test/feed", Title: "Loud"})
	quiet, _ := s.UpsertFeed(ctx, models.Feed{URL: "https://quiet.test/feed", Title: "Quiet"})
	_, _ = s.Subscribe(ctx, models.Subscription{UserID: u.ID, FeedID: loud.ID})
	subQuiet, _ := s.Subscribe(ctx, models.Subscription{UserID: u.ID, FeedID: quiet.ID})

	// Two unread articles per feed.
	_, _, _ = s.UpsertArticle(ctx, mkArticle(loud.ID, "l1", "l-1", "hl1", 1000))
	_, _, _ = s.UpsertArticle(ctx, mkArticle(loud.ID, "l2", "l-2", "hl2", 1500))
	_, _, _ = s.UpsertArticle(ctx, mkArticle(quiet.ID, "q1", "q-1", "hq1", 1000))
	_, _, _ = s.UpsertArticle(ctx, mkArticle(quiet.ID, "q2", "q-2", "hq2", 1500))

	// Mute the quiet subscription.
	mute := true
	if err := s.UpdateSubscription(ctx, u.ID, subQuiet.ID, UpdateSubscriptionPatch{Muted: &mute}); err != nil {
		t.Fatal(err)
	}

	list, err := s.ListFeedsForUser(ctx, u.ID, 0, false, 0)
	if err != nil {
		t.Fatal(err)
	}
	gotByURL := map[string]int{}
	for _, f := range list {
		gotByURL[f.URL] = f.Unread
	}
	if gotByURL["https://loud.test/feed"] != 2 {
		t.Errorf("loud (unmuted) unread = %d, want 2", gotByURL["https://loud.test/feed"])
	}
	if gotByURL["https://quiet.test/feed"] != 0 {
		t.Errorf("quiet (muted) unread = %d, want 0 (muted feeds must not count)", gotByURL["https://quiet.test/feed"])
	}
}

func TestFeeds_UnsubscribeKeepsFeedWhenOthersSubscribed(t *testing.T) {
	s := NewTest(t)
	ctx := context.Background()
	a, _ := s.CreateUser(ctx, models.User{Username: "a", PasswordHash: "h"})
	b, _ := s.CreateUser(ctx, models.User{Username: "b", PasswordHash: "h"})
	f, _ := s.UpsertFeed(ctx, models.Feed{URL: "https://x.test/feed", Title: "X"})
	subA, _ := s.Subscribe(ctx, models.Subscription{UserID: a.ID, FeedID: f.ID})
	_, _ = s.Subscribe(ctx, models.Subscription{UserID: b.ID, FeedID: f.ID})

	if err := s.Unsubscribe(ctx, a.ID, subA.ID); err != nil {
		t.Fatal(err)
	}
	// Feed should still exist.
	if _, err := s.GetFeed(ctx, f.ID); err != nil {
		t.Errorf("feed should survive: %v", err)
	}
}

func TestFeeds_UnsubscribeDropsFeedWhenLast(t *testing.T) {
	s := NewTest(t)
	ctx := context.Background()
	a, _ := s.CreateUser(ctx, models.User{Username: "a", PasswordHash: "h"})
	f, _ := s.UpsertFeed(ctx, models.Feed{URL: "https://x.test/feed", Title: "X"})
	subA, _ := s.Subscribe(ctx, models.Subscription{UserID: a.ID, FeedID: f.ID})

	if err := s.Unsubscribe(ctx, a.ID, subA.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetFeed(ctx, f.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("feed should be deleted, got %v", err)
	}
}

func TestFeeds_UnsubscribeCrossUserForbidden(t *testing.T) {
	s := NewTest(t)
	ctx := context.Background()
	a, _ := s.CreateUser(ctx, models.User{Username: "a", PasswordHash: "h"})
	b, _ := s.CreateUser(ctx, models.User{Username: "b", PasswordHash: "h"})
	f, _ := s.UpsertFeed(ctx, models.Feed{URL: "https://x.test/feed", Title: "X"})
	subA, _ := s.Subscribe(ctx, models.Subscription{UserID: a.ID, FeedID: f.ID})

	// B tries to unsubscribe A's subscription by ID.
	if err := s.Unsubscribe(ctx, b.ID, subA.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("cross-user unsubscribe should be ErrNotFound, got %v", err)
	}
}

func TestFeeds_UpdateSubscriptionCategory(t *testing.T) {
	s := NewTest(t)
	ctx := context.Background()
	u, _ := s.CreateUser(ctx, models.User{Username: "u", PasswordHash: "h"})
	c, _ := s.CreateCategory(ctx, models.Category{UserID: u.ID, Name: "C"})
	f, _ := s.UpsertFeed(ctx, models.Feed{URL: "https://x.test/feed", Title: "X"})
	sub, _ := s.Subscribe(ctx, models.Subscription{UserID: u.ID, FeedID: f.ID})

	if err := s.UpdateSubscription(ctx, u.ID, sub.ID, UpdateSubscriptionPatch{CategoryID: &c.ID}); err != nil {
		t.Fatal(err)
	}
	got, _ := s.GetSubscriptionByID(ctx, u.ID, sub.ID)
	if got.CategoryID == nil || *got.CategoryID != c.ID {
		t.Errorf("category not set: %+v", got)
	}

	if err := s.UpdateSubscription(ctx, u.ID, sub.ID, UpdateSubscriptionPatch{ClearCategory: true}); err != nil {
		t.Fatal(err)
	}
	got, _ = s.GetSubscriptionByID(ctx, u.ID, sub.ID)
	if got.CategoryID != nil {
		t.Errorf("category should be cleared")
	}
}

func TestFeeds_UpdateSubscriptionRejectsForeignCategory(t *testing.T) {
	s := NewTest(t)
	ctx := context.Background()
	alice, _ := s.CreateUser(ctx, models.User{Username: "alice", PasswordHash: "h"})
	bob, _ := s.CreateUser(ctx, models.User{Username: "bob", PasswordHash: "h"})
	bobCat, _ := s.CreateCategory(ctx, models.Category{UserID: bob.ID, Name: "Bob"})
	f, _ := s.UpsertFeed(ctx, models.Feed{URL: "https://x.test/feed", Title: "X"})
	sub, _ := s.Subscribe(ctx, models.Subscription{UserID: alice.ID, FeedID: f.ID})

	// Alice cannot file her subscription under Bob's category id.
	if err := s.UpdateSubscription(ctx, alice.ID, sub.ID, UpdateSubscriptionPatch{CategoryID: &bobCat.ID}); !errors.Is(err, ErrNotFound) {
		t.Errorf("foreign category = %v, want ErrNotFound", err)
	}
	got, _ := s.GetSubscriptionByID(ctx, alice.ID, sub.ID)
	if got.CategoryID != nil {
		t.Errorf("subscription category should be unchanged: %+v", got)
	}
}

func TestFeeds_DueAndFetchUpdate(t *testing.T) {
	s := NewTest(t)
	ctx := context.Background()
	f, _ := s.UpsertFeed(ctx, models.Feed{URL: "https://x.test/feed", Title: "X"})
	u, _ := s.CreateUser(ctx, models.User{Username: "u", PasswordHash: "h"})
	_, _ = s.Subscribe(ctx, models.Subscription{UserID: u.ID, FeedID: f.ID})

	// Never-fetched feed counts as due.
	due, err := s.FeedsDue(ctx, time.Now().Unix(), 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(due) != 1 || due[0].ID != f.ID {
		t.Errorf("expected feed due, got %d", len(due))
	}

	now := time.Now().Unix()
	next := now + 3600
	etag := `"abc"`
	if err := s.UpdateFeedFetch(ctx, f.ID, UpdateFeedFetchPatch{
		LastFetched: now, NextFetch: next, ErrorCount: 0, ETag: &etag,
	}); err != nil {
		t.Fatal(err)
	}

	// No longer due.
	due, _ = s.FeedsDue(ctx, now, 10)
	if len(due) != 0 {
		t.Errorf("expected 0 due, got %d", len(due))
	}

	got, _ := s.GetFeed(ctx, f.ID)
	if got.ETag != `"abc"` || got.NextFetch != next {
		t.Errorf("fetch update lost: %+v", got)
	}
}

// Same contract as UpdateCategory: an empty patch on a subscription the caller
// doesn't own is ErrNotFound, not a silent success.
func TestUpdateSubscription_EmptyPatchChecksOwnership(t *testing.T) {
	s := NewTest(t)
	ctx := context.Background()
	a, _ := s.CreateUser(ctx, models.User{Username: "a", PasswordHash: "h"})
	b, _ := s.CreateUser(ctx, models.User{Username: "b", PasswordHash: "h"})
	f, _ := s.UpsertFeed(ctx, models.Feed{URL: "https://x.test/feed", Title: "X"})
	sub, err := s.Subscribe(ctx, models.Subscription{UserID: a.ID, FeedID: f.ID})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateSubscription(ctx, a.ID, sub.ID, UpdateSubscriptionPatch{}); err != nil {
		t.Errorf("own subscription, empty patch = %v, want nil", err)
	}
	if err := s.UpdateSubscription(ctx, b.ID, sub.ID, UpdateSubscriptionPatch{}); !errors.Is(err, ErrNotFound) {
		t.Errorf("foreign subscription, empty patch = %v, want ErrNotFound", err)
	}
	if err := s.UpdateSubscription(ctx, a.ID, 999999, UpdateSubscriptionPatch{}); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing subscription, empty patch = %v, want ErrNotFound", err)
	}
}

// A last-subscriber unsubscribe must not cascade away a share the recipient
// still holds (nor the recipient's star on it). The feed row is kept, but it
// must stop being polled.
func TestUnsubscribe_KeepsSharedArticleForRecipient(t *testing.T) {
	s := NewTest(t)
	ctx := context.Background()
	alice, _ := s.CreateUser(ctx, models.User{Username: "alice", PasswordHash: "h"})
	bob, _ := s.CreateUser(ctx, models.User{Username: "bob", PasswordHash: "h"})
	f, _ := s.UpsertFeed(ctx, models.Feed{URL: "https://x.test/feed", Title: "X"})
	sub, _ := s.Subscribe(ctx, models.Subscription{UserID: alice.ID, FeedID: f.ID})
	art, _, _ := s.UpsertArticle(ctx, mkArticle(f.ID, "g1", "Shared", "h1", 1000))
	if _, err := s.CreateShare(ctx, models.Share{ArticleID: art.ID, FromUser: alice.ID, ToUser: bob.ID}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetStarred(ctx, bob.ID, art.ID, true); err != nil {
		t.Fatal(err)
	}

	if err := s.Unsubscribe(ctx, alice.ID, sub.ID); err != nil {
		t.Fatal(err)
	}

	list, err := s.ListArticles(ctx, bob.ID, ListArticlesQuery{View: "shared"})
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].ID != art.ID {
		t.Fatalf("recipient's shared view after sender unsubscribed = %+v, want the shared article", list)
	}
	if st, _ := s.GetState(ctx, bob.ID, art.ID); !st.IsStarred {
		t.Error("recipient's star was lost")
	}
	due, err := s.FeedsDue(ctx, time.Now().Unix()+1e6, 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range due {
		if d.ID == f.ID {
			t.Error("subscriber-less kept feed must not be polled")
		}
	}
}

// Every kind of reference that the retention prune protects (plus user tags)
// must keep a subscriber-less feed, and so its articles, alive; once the
// reference is gone the sweep deletes the feed.
func TestUnsubscribe_KeepsFeedWhileArticleReferenced(t *testing.T) {
	type refFn func(s *Store, ctx context.Context, userID, articleID int64) error
	// Clearing star/later goes through SQL: SetStarred/SetLater only write
	// state for articles the user is subscribed to or was shared, and the
	// subscription is gone by the time the reference is dropped.
	exec := func(q string) refFn {
		return func(s *Store, ctx context.Context, u, a int64) error {
			_, err := s.DB.ExecContext(ctx, q, a)
			return err
		}
	}
	cases := map[string]struct{ ref, unref refFn }{
		"star": {
			ref:   func(s *Store, ctx context.Context, u, a int64) error { return s.SetStarred(ctx, u, a, true) },
			unref: exec(`UPDATE article_state SET is_starred = 0 WHERE article_id = ?`),
		},
		"later": {
			ref:   func(s *Store, ctx context.Context, u, a int64) error { return s.SetLater(ctx, u, a, true) },
			unref: exec(`UPDATE article_state SET is_later = 0 WHERE article_id = ?`),
		},
		"share": {
			ref: func(s *Store, ctx context.Context, u, a int64) error {
				r, err := s.CreateUser(ctx, models.User{Username: "r", PasswordHash: "h"})
				if err != nil {
					return err
				}
				_, err = s.CreateShare(ctx, models.Share{ArticleID: a, FromUser: u, ToUser: r.ID})
				return err
			},
			unref: exec(`DELETE FROM shares WHERE article_id = ?`),
		},
		"tag": {
			ref:   func(s *Store, ctx context.Context, u, a int64) error { return s.AddArticleTag(ctx, u, a, "keep") },
			unref: func(s *Store, ctx context.Context, u, a int64) error { return s.RemoveArticleTag(ctx, u, a, "keep") },
		},
		"board": {
			ref: func(s *Store, ctx context.Context, u, a int64) error {
				b, err := s.CreateBoard(ctx, models.Board{UserID: u, Name: "b"})
				if err != nil {
					return err
				}
				return s.AddArticleToBoard(ctx, u, b.ID, a)
			},
			unref: func(s *Store, ctx context.Context, u, a int64) error {
				bs, err := s.ListBoards(ctx, u)
				if err != nil {
					return err
				}
				return s.RemoveArticleFromBoard(ctx, u, bs[0].ID, a)
			},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			s := NewTest(t)
			ctx := context.Background()
			u, _ := s.CreateUser(ctx, models.User{Username: "u", PasswordHash: "h"})
			f, _ := s.UpsertFeed(ctx, models.Feed{URL: "https://x.test/feed", Title: "X"})
			sub, _ := s.Subscribe(ctx, models.Subscription{UserID: u.ID, FeedID: f.ID})
			art, _, _ := s.UpsertArticle(ctx, mkArticle(f.ID, "g1", "T", "h1", 1000))
			if err := tc.ref(s, ctx, u.ID, art.ID); err != nil {
				t.Fatal(err)
			}
			if err := s.Unsubscribe(ctx, u.ID, sub.ID); err != nil {
				t.Fatal(err)
			}
			if _, err := s.GetArticle(ctx, art.ID); err != nil {
				t.Fatalf("referenced article was deleted with its feed: %v", err)
			}
			if _, err := s.SweepOrphanFeeds(ctx); err != nil {
				t.Fatal(err)
			}
			if _, err := s.GetFeed(ctx, f.ID); err != nil {
				t.Fatalf("sweep deleted a feed whose article is still referenced: %v", err)
			}
			if err := tc.unref(s, ctx, u.ID, art.ID); err != nil {
				t.Fatal(err)
			}
			n, err := s.SweepOrphanFeeds(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.GetFeed(ctx, f.ID); !errors.Is(err, ErrNotFound) || n != 1 {
				t.Errorf("unreferenced subscriber-less feed should be swept: n=%d err=%v", n, err)
			}
		})
	}
}

// RepointSubscriptionFeed and DeleteUser drop orphaned feeds like Unsubscribe
// does, so they must apply the same keep-while-referenced rule.
func TestRepointAndDeleteUser_KeepReferencedFeed(t *testing.T) {
	s := NewTest(t)
	ctx := context.Background()
	alice, _ := s.CreateUser(ctx, models.User{Username: "alice", PasswordHash: "h"})
	old, _ := s.UpsertFeed(ctx, models.Feed{URL: "https://old.test/feed", Title: "Old"})
	sub, _ := s.Subscribe(ctx, models.Subscription{UserID: alice.ID, FeedID: old.ID})
	art, _, _ := s.UpsertArticle(ctx, mkArticle(old.ID, "g1", "T", "h1", 1000))
	if err := s.SetStarred(ctx, alice.ID, art.ID, true); err != nil {
		t.Fatal(err)
	}
	newFeed, _ := s.UpsertFeed(ctx, models.Feed{URL: "https://new.test/feed", Title: "New"})
	if err := s.RepointSubscriptionFeed(ctx, alice.ID, sub.ID, newFeed.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetArticle(ctx, art.ID); err != nil {
		t.Errorf("repoint deleted a starred article: %v", err)
	}

	// bob is the sole subscriber of solo and shares an article to alice, who
	// stars it. Deleting bob cascades his share, but alice's star remains.
	bob, _ := s.CreateUser(ctx, models.User{Username: "bob", PasswordHash: "h"})
	solo, _ := s.UpsertFeed(ctx, models.Feed{URL: "https://solo.test/feed", Title: "Solo"})
	_, _ = s.Subscribe(ctx, models.Subscription{UserID: bob.ID, FeedID: solo.ID})
	soloArt, _, _ := s.UpsertArticle(ctx, mkArticle(solo.ID, "s1", "S", "hs", 1000))
	if _, err := s.CreateShare(ctx, models.Share{ArticleID: soloArt.ID, FromUser: bob.ID, ToUser: alice.ID}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetStarred(ctx, alice.ID, soloArt.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteUser(ctx, bob.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetArticle(ctx, soloArt.ID); err != nil {
		t.Errorf("DeleteUser's orphan sweep deleted another user's starred article: %v", err)
	}
}

// Only fetchable feeds are due: an email inbox (kind='email') and a synthetic
// non-http(s) feed such as the TT-RSS import feed have nothing to poll, even
// when subscribed and with next_fetch NULL or in the past.
func TestFeedsDue_SkipsNonFetchableFeeds(t *testing.T) {
	s := NewTest(t)
	ctx := context.Background()
	u, _ := s.CreateUser(ctx, models.User{Username: "u", PasswordHash: "h"})
	inbox, err := s.EnsureInbox(ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	imp, _ := s.UpsertFeed(ctx, models.Feed{URL: "ttrss-import://1", Title: "Imported", NextFetch: 1})
	_, _ = s.Subscribe(ctx, models.Subscription{UserID: u.ID, FeedID: imp.ID})
	rss, _ := s.UpsertFeed(ctx, models.Feed{URL: "https://x.test/feed", Title: "X"})
	_, _ = s.Subscribe(ctx, models.Subscription{UserID: u.ID, FeedID: rss.ID})

	due, err := s.FeedsDue(ctx, time.Now().Unix()+1e6, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(due) != 1 || due[0].ID != rss.ID {
		t.Errorf("due = %+v, want only the https feed (inbox feed %d, import feed %d excluded)",
			due, inbox.FeedID, imp.ID)
	}
}
