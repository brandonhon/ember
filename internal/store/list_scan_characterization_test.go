package store

import (
	"context"
	"reflect"
	"testing"

	"github.com/brandonhon/ember/internal/models"
)

// Characterization tests pinning the row-scan behaviour of list functions
// that had no direct store-level test: column-to-field mapping, ordering,
// int→bool conversion, and nil (not empty) results when no rows match.

func TestListArticleTags_SortedScopedNilWhenEmpty(t *testing.T) {
	s := NewTest(t)
	ctx := context.Background()
	alice, feedID := seedUserAndFeed(t, s, "alice")
	bob, _ := s.CreateUser(ctx, models.User{Username: "bob", PasswordHash: "h"})
	art, _, _ := s.UpsertArticle(ctx, mkArticle(feedID, "g1", "T", "h1", 1000))

	got, err := s.ListArticleTags(ctx, alice, art.ID)
	if err != nil || got != nil {
		t.Fatalf("empty: got %#v err %v, want nil slice", got, err)
	}
	for _, tag := range []string{"zeta", "alpha"} {
		if err := s.AddArticleTag(ctx, alice, art.ID, tag); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.AddArticleTag(ctx, bob.ID, art.ID, "bobs"); err != nil {
		t.Fatal(err)
	}
	got, err = s.ListArticleTags(ctx, alice, art.ID)
	if err != nil || !reflect.DeepEqual(got, []string{"alpha", "zeta"}) {
		t.Fatalf("got %#v err %v", got, err)
	}
}

func TestListUserTags_CountsPerTagNilWhenEmpty(t *testing.T) {
	s := NewTest(t)
	ctx := context.Background()
	alice, feedID := seedUserAndFeed(t, s, "alice")
	a1, _, _ := s.UpsertArticle(ctx, mkArticle(feedID, "g1", "T1", "h1", 1000))
	a2, _, _ := s.UpsertArticle(ctx, mkArticle(feedID, "g2", "T2", "h2", 1001))

	got, err := s.ListUserTags(ctx, alice)
	if err != nil || got != nil {
		t.Fatalf("empty: got %#v err %v, want nil slice", got, err)
	}
	_ = s.AddArticleTag(ctx, alice, a1.ID, "x")
	_ = s.AddArticleTag(ctx, alice, a2.ID, "x")
	_ = s.AddArticleTag(ctx, alice, a1.ID, "b")
	got, err = s.ListUserTags(ctx, alice)
	want := []TagWithCount{{Tag: "b", Count: 1}, {Tag: "x", Count: 2}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v err %v, want %#v", got, err, want)
	}
}

func TestListUnsummarizedIDs_NewestFirstWithLimit(t *testing.T) {
	s := NewTest(t)
	ctx := context.Background()
	_, feedID := seedUserAndFeed(t, s, "alice")

	got, err := s.ListUnsummarizedIDs(ctx, 10)
	if err != nil || got != nil {
		t.Fatalf("empty: got %#v err %v, want nil slice", got, err)
	}
	a1, _, _ := s.UpsertArticle(ctx, mkArticle(feedID, "g1", "T1", "h1", 1000))
	a2, _, _ := s.UpsertArticle(ctx, mkArticle(feedID, "g2", "T2", "h2", 1001))
	a3, _, _ := s.UpsertArticle(ctx, mkArticle(feedID, "g3", "T3", "h3", 1002))
	if err := s.UpdateSummary(ctx, a2.ID, "sum", "m"); err != nil {
		t.Fatal(err)
	}
	got, err = s.ListUnsummarizedIDs(ctx, 10)
	if err != nil || !reflect.DeepEqual(got, []int64{a3.ID, a1.ID}) {
		t.Fatalf("got %v err %v, want [%d %d]", got, err, a3.ID, a1.ID)
	}
	got, _ = s.ListUnsummarizedIDs(ctx, 1)
	if !reflect.DeepEqual(got, []int64{a3.ID}) {
		t.Fatalf("limit 1: got %v", got)
	}
}

func TestListEnabledDigests_OnlyEnabledAllFields(t *testing.T) {
	s := NewTest(t)
	ctx := context.Background()
	u1, _ := s.CreateUser(ctx, models.User{Username: "u1", PasswordHash: "h"})
	u2, _ := s.CreateUser(ctx, models.User{Username: "u2", PasswordHash: "h"})

	got, err := s.ListEnabledDigests(ctx)
	if err != nil || got != nil {
		t.Fatalf("empty: got %#v err %v, want nil slice", got, err)
	}
	want := models.UserDigest{
		UserID: u1.ID, Enabled: true, ViewKind: "feed", ViewValue: "7",
		HourUTC: 9, MinuteUTC: 30, LastSentAt: 1234, EmailOverride: "o@x.test",
	}
	if err := s.UpsertDigest(ctx, want); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertDigest(ctx, models.UserDigest{UserID: u2.ID, ViewKind: "smart", ViewValue: "fresh"}); err != nil {
		t.Fatal(err)
	}
	got, err = s.ListEnabledDigests(ctx)
	if err != nil || !reflect.DeepEqual(got, []models.UserDigest{want}) {
		t.Fatalf("got %#v err %v", got, err)
	}
}

func TestListSubscriberIDs_ReturnsEverySubscriber(t *testing.T) {
	s := NewTest(t)
	ctx := context.Background()
	alice, feedID := seedUserAndFeed(t, s, "alice")
	bob, _ := s.CreateUser(ctx, models.User{Username: "bob", PasswordHash: "h"})
	other, _ := s.UpsertFeed(ctx, models.Feed{URL: "https://other.test/feed", Title: "O"})

	got, err := s.ListSubscriberIDs(ctx, other.ID)
	if err != nil || got != nil {
		t.Fatalf("empty: got %#v err %v, want nil slice", got, err)
	}
	_, _ = s.Subscribe(ctx, models.Subscription{UserID: bob.ID, FeedID: feedID})
	got, err = s.ListSubscriberIDs(ctx, feedID)
	if err != nil || len(got) != 2 || !containsID(got, alice) || !containsID(got, bob.ID) {
		t.Fatalf("got %v err %v, want alice %d + bob %d", got, err, alice, bob.ID)
	}
}

func TestListPasskeys_NewestFirstWithFlags(t *testing.T) {
	s := NewTest(t)
	ctx := context.Background()
	u, _ := s.CreateUser(ctx, models.User{Username: "u", PasswordHash: "h"})

	got, err := s.ListPasskeys(ctx, u.ID)
	if err != nil || got != nil {
		t.Fatalf("empty: got %#v err %v, want nil slice", got, err)
	}
	older, err := s.InsertPasskey(ctx, models.Passkey{
		UserID: u.ID, CredentialID: []byte("c1"), PublicKey: []byte("pk1"),
		AttestationTyp: "none", AAGUID: []byte("ag1"), SignCount: 3,
		Transports: "usb", BackupEligible: true, Name: "old", CreatedAt: 100,
	})
	if err != nil {
		t.Fatal(err)
	}
	newer, err := s.InsertPasskey(ctx, models.Passkey{
		UserID: u.ID, CredentialID: []byte("c2"), PublicKey: []byte("pk2"),
		AttestationTyp: "packed", AAGUID: []byte("ag2"), SignCount: 7,
		Transports: "internal", BackupState: true, Name: "new", CreatedAt: 200,
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err = s.ListPasskeys(ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, []models.Passkey{newer, older}) {
		t.Fatalf("got %#v\nwant %#v", got, []models.Passkey{newer, older})
	}
}

func TestListUsersPublic_ProjectsIdentityByID(t *testing.T) {
	s := NewTest(t)
	ctx := context.Background()

	got, err := s.ListUsersPublic(ctx)
	if err != nil || got != nil {
		t.Fatalf("empty: got %#v err %v, want nil slice", got, err)
	}
	a, _ := s.CreateUser(ctx, models.User{Username: "a", Email: "a@x.test", PasswordHash: "h"})
	b, _ := s.CreateUser(ctx, models.User{Username: "b", PasswordHash: "h"})
	admin := true
	if err := s.UpdateUser(ctx, b.ID, UpdateUserPatch{IsAdmin: &admin}); err != nil {
		t.Fatal(err)
	}
	got, err = s.ListUsersPublic(ctx)
	want := []PublicUser{
		{ID: a.ID, Username: "a", Email: "a@x.test", CreatedAt: a.CreatedAt},
		{ID: b.ID, Username: "b", IsAdmin: true, CreatedAt: b.CreatedAt},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v err %v\nwant %#v", got, err, want)
	}
}

func TestListSavedSearches_OrderedByNameScoped(t *testing.T) {
	s := NewTest(t)
	ctx := context.Background()
	u, _ := s.CreateUser(ctx, models.User{Username: "u", PasswordHash: "h"})
	other, _ := s.CreateUser(ctx, models.User{Username: "o", PasswordHash: "h"})

	got, err := s.ListSavedSearches(ctx, u.ID)
	if err != nil || got != nil {
		t.Fatalf("empty: got %#v err %v, want nil slice", got, err)
	}
	z, _ := s.CreateSavedSearch(ctx, models.SavedSearch{UserID: u.ID, Name: "zed", Query: "q1"})
	a, _ := s.CreateSavedSearch(ctx, models.SavedSearch{UserID: u.ID, Name: "abc", Query: "q2"})
	_, _ = s.CreateSavedSearch(ctx, models.SavedSearch{UserID: other.ID, Name: "mine", Query: "q3"})
	got, err = s.ListSavedSearches(ctx, u.ID)
	if err != nil || !reflect.DeepEqual(got, []models.SavedSearch{a, z}) {
		t.Fatalf("got %#v err %v", got, err)
	}
}

func TestListBoards_SummarizeFlagFromRow(t *testing.T) {
	s := NewTest(t)
	ctx := context.Background()
	u, _ := s.CreateUser(ctx, models.User{Username: "u", PasswordHash: "h"})

	got, err := s.ListBoards(ctx, u.ID)
	if err != nil || got != nil {
		t.Fatalf("empty: got %#v err %v, want nil slice", got, err)
	}
	b, _ := s.CreateBoard(ctx, models.Board{UserID: u.ID, Name: "B"})
	a, _ := s.CreateBoard(ctx, models.Board{UserID: u.ID, Name: "a"})
	if err := s.UpdateBoard(ctx, u.ID, b.ID, false); err != nil {
		t.Fatal(err)
	}
	got, err = s.ListBoards(ctx, u.ID)
	if err != nil || len(got) != 2 {
		t.Fatalf("got %#v err %v", got, err)
	}
	if got[0].ID != a.ID || !got[0].Summarize || got[0].Name != "a" || got[0].UserID != u.ID || got[0].CreatedAt != a.CreatedAt {
		t.Errorf("first board = %+v, want %+v with summarize", got[0], a)
	}
	if got[1].ID != b.ID || got[1].Summarize {
		t.Errorf("second board = %+v, want id %d summarize=false", got[1], b.ID)
	}
}

func TestInbox_SeenFlagAndFields(t *testing.T) {
	s := NewTest(t)
	ctx := context.Background()
	alice, feedID := seedUserAndFeed(t, s, "alice")
	bob, _ := s.CreateUser(ctx, models.User{Username: "bob", PasswordHash: "h"})
	art, _, _ := s.UpsertArticle(ctx, mkArticle(feedID, "g1", "T", "h1", 1000))

	got, err := s.Inbox(ctx, bob.ID, false, 50)
	if err != nil || got != nil {
		t.Fatalf("empty: got %#v err %v, want nil slice", got, err)
	}
	sh, err := s.CreateShare(ctx, models.Share{ArticleID: art.ID, FromUser: alice, ToUser: bob.ID, Note: "look"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.MarkShareSeen(ctx, bob.ID, sh.ID); err != nil {
		t.Fatal(err)
	}
	got, err = s.Inbox(ctx, bob.ID, false, 50)
	want := models.Share{ID: sh.ID, ArticleID: art.ID, FromUser: alice, ToUser: bob.ID, Note: "look", CreatedAt: sh.CreatedAt, Seen: true}
	if err != nil || !reflect.DeepEqual(got, []models.Share{want}) {
		t.Fatalf("got %#v err %v\nwant %#v", got, err, want)
	}
}

func TestListFeedsForUser_SubscriptionFieldsFromRow(t *testing.T) {
	s := NewTest(t)
	ctx := context.Background()
	u, _ := s.CreateUser(ctx, models.User{Username: "u", PasswordHash: "h"})

	got, err := s.ListFeedsForUser(ctx, u.ID, 0, false, 0)
	if err != nil || got != nil {
		t.Fatalf("empty: got %#v err %v, want nil slice", got, err)
	}
	f, _ := s.UpsertFeed(ctx, models.Feed{URL: "https://f.test/feed", Title: "F", SiteURL: "https://f.test"})
	sub, _ := s.Subscribe(ctx, models.Subscription{UserID: u.ID, FeedID: f.ID})
	c, _ := s.CreateCategory(ctx, models.Category{UserID: u.ID, Name: "C"})
	title, muted, summarize, mode := "Override", true, false, "on_demand"
	if err := s.UpdateSubscription(ctx, u.ID, sub.ID, UpdateSubscriptionPatch{
		CategoryID: &c.ID, TitleOverride: &title, Muted: &muted, Summarize: &summarize, SummarizeMode: &mode,
	}); err != nil {
		t.Fatal(err)
	}
	got, err = s.ListFeedsForUser(ctx, u.ID, 0, false, 0)
	if err != nil || len(got) != 1 {
		t.Fatalf("got %#v err %v", got, err)
	}
	g := got[0]
	if g.ID != f.ID || g.URL != f.URL || g.SiteURL != "https://f.test" || g.Title != "F" ||
		g.SubscriptionID != sub.ID || g.CategoryID == nil || *g.CategoryID != c.ID ||
		g.TitleOverride != "Override" || !g.Muted || g.Summarize || g.SummarizeMode != "on_demand" {
		t.Errorf("row = %+v", g)
	}

	// Uncategorized, unmuted, summarizing: the NULL category stays a nil
	// pointer and the int flags map back to their bools.
	f2, _ := s.UpsertFeed(ctx, models.Feed{URL: "https://g.test/feed", Title: "G"})
	_, _ = s.Subscribe(ctx, models.Subscription{UserID: u.ID, FeedID: f2.ID})
	got, _ = s.ListFeedsForUser(ctx, u.ID, 0, false, 0)
	for _, g := range got {
		if g.ID == f2.ID && (g.CategoryID != nil || g.Muted || !g.Summarize) {
			t.Errorf("plain sub row = %+v", g)
		}
	}
}

func TestFeverItemIDsAndItems_EmptyIsNonNil(t *testing.T) {
	s := NewTest(t)
	ctx := context.Background()
	u, _ := seedUserAndFeed(t, s, "alice")

	ids, err := s.FeverItemIDs(ctx, u, "unread")
	if err != nil || ids == nil || len(ids) != 0 {
		t.Fatalf("FeverItemIDs empty: got %#v err %v, want non-nil empty", ids, err)
	}
	items, err := s.FeverItems(ctx, u, FeverItemQuery{})
	if err != nil || items == nil || len(items) != 0 {
		t.Fatalf("FeverItems empty: got %#v err %v, want non-nil empty", items, err)
	}
}

func TestUserStatsSnapshot_TopFeedsByReadCount(t *testing.T) {
	s := NewTest(t)
	ctx := context.Background()
	u, f1 := seedUserAndFeed(t, s, "alice")

	st, err := s.UserStatsSnapshot(ctx, u)
	if err != nil || st.TopFeeds != nil {
		t.Fatalf("empty: got %#v err %v, want nil TopFeeds", st.TopFeeds, err)
	}
	f2, _ := s.UpsertFeed(ctx, models.Feed{URL: "https://two.test/feed", Title: "Two"})
	sub2, _ := s.Subscribe(ctx, models.Subscription{UserID: u, FeedID: f2.ID})
	over := "Renamed"
	if err := s.UpdateSubscription(ctx, u, sub2.ID, UpdateSubscriptionPatch{TitleOverride: &over}); err != nil {
		t.Fatal(err)
	}
	a1, _, _ := s.UpsertArticle(ctx, mkArticle(f1, "g1", "T1", "h1", 1000))
	a2, _, _ := s.UpsertArticle(ctx, mkArticle(f2.ID, "g2", "T2", "h2", 1001))
	a3, _, _ := s.UpsertArticle(ctx, mkArticle(f2.ID, "g3", "T3", "h3", 1002))
	if err := s.SetRead(ctx, u, []int64{a1.ID, a2.ID, a3.ID}, true); err != nil {
		t.Fatal(err)
	}
	st, err = s.UserStatsSnapshot(ctx, u)
	want := []TopFeed{{FeedID: f2.ID, Title: "Renamed", ReadCount: 2}, {FeedID: f1, Title: "alice", ReadCount: 1}}
	if err != nil || !reflect.DeepEqual(st.TopFeeds, want) {
		t.Fatalf("got %#v err %v, want %#v", st.TopFeeds, err, want)
	}
}
