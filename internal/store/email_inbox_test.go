package store

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/brandonhon/ember/internal/models"
)

// Rotating keeps the feed id, hands out a fresh handle, and leaves the old
// handle resolving only until the 7-day grace cutoff.
func TestRotateInbox_GraceThenDead(t *testing.T) {
	s := NewTest(t)
	ctx := context.Background()
	now := time.Unix(1700000000, 0)
	s.Now = func() time.Time { return now }
	alice, _ := s.CreateUser(ctx, models.User{Username: "alice", PasswordHash: "h"})

	if _, err := s.RotateInbox(ctx, alice.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("rotate without inbox: err=%v, want ErrNotFound", err)
	}

	old, err := s.EnsureInbox(ctx, alice.ID)
	if err != nil {
		t.Fatal(err)
	}
	rot, err := s.RotateInbox(ctx, alice.ID)
	if err != nil {
		t.Fatal(err)
	}
	if rot.Handle == old.Handle || rot.Handle == "" {
		t.Fatalf("rotated handle %q, old %q: want a new non-empty handle", rot.Handle, old.Handle)
	}
	if rot.FeedID != old.FeedID {
		t.Errorf("rotated feed id %d, want unchanged %d", rot.FeedID, old.FeedID)
	}
	if again, _ := s.EnsureInbox(ctx, alice.ID); again.Handle != rot.Handle {
		t.Errorf("EnsureInbox after rotate = %q, want active handle %q", again.Handle, rot.Handle)
	}

	resolve := func(handle string) (int64, int64, bool) {
		t.Helper()
		u, f, ok, err := s.ResolveInbox(ctx, handle)
		if err != nil {
			t.Fatal(err)
		}
		return u, f, ok
	}
	if u, f, ok := resolve(rot.Handle); !ok || u != alice.ID || f != old.FeedID {
		t.Errorf("new handle resolves to (%d,%d,%v), want (%d,%d,true)", u, f, ok, alice.ID, old.FeedID)
	}
	if u, _, ok := resolve(old.Handle); !ok || u != alice.ID {
		t.Errorf("old handle inside grace: ok=%v user=%d, want still resolving to alice", ok, u)
	}
	if _, _, ok := resolve("NOSUCHHANDLE"); ok {
		t.Error("unknown handle resolved")
	}

	now = now.Add(7*24*time.Hour + time.Second)
	if _, _, ok := resolve(old.Handle); ok {
		t.Error("old handle still resolves after the grace window")
	}
	if _, _, ok := resolve(rot.Handle); !ok {
		t.Error("active handle stopped resolving")
	}
}

// IngestEmail lands the message on the inbox feed it was resolved to (and only
// that one), with the HTML body sanitized.
func TestIngestEmail_LandsSanitizedOnInboxFeed(t *testing.T) {
	s := NewTest(t)
	ctx := context.Background()
	alice, _ := s.CreateUser(ctx, models.User{Username: "alice", PasswordHash: "h"})
	bob, _ := s.CreateUser(ctx, models.User{Username: "bob", PasswordHash: "h"})
	ai, _ := s.EnsureInbox(ctx, alice.ID)
	bi, _ := s.EnsureInbox(ctx, bob.ID)

	raw := "From: News <news@example.com>\r\n" +
		"To: x@mail.test\r\n" +
		"Subject: Weekly digest\r\n" +
		"Message-Id: <m1@example.com>\r\n" +
		"Content-Type: text/html; charset=utf-8\r\n\r\n" +
		`<p onclick="steal()">Hello <b>reader</b></p><script>alert(1)</script>`
	if err := s.IngestEmail(ctx, alice.ID, ai.FeedID, []byte(raw)); err != nil {
		t.Fatal(err)
	}
	if err := s.IngestEmail(ctx, alice.ID, ai.FeedID, []byte("not a message")); err == nil {
		t.Error("garbage message ingested without error")
	}

	count := func(feedID int64) int {
		var n int
		if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM articles WHERE feed_id = ?`, feedID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := count(ai.FeedID); n != 1 {
		t.Fatalf("alice's inbox feed has %d articles, want 1", n)
	}
	if n := count(bi.FeedID); n != 0 {
		t.Fatalf("bob's inbox feed has %d articles, want 0", n)
	}

	var title, html string
	if err := s.DB.QueryRowContext(ctx,
		`SELECT title, content_html FROM articles WHERE feed_id = ?`, ai.FeedID).Scan(&title, &html); err != nil {
		t.Fatal(err)
	}
	if title != "Weekly digest" {
		t.Errorf("title = %q", title)
	}
	if !strings.Contains(html, "<b>reader</b>") {
		t.Errorf("content_html lost the safe markup: %q", html)
	}
	if strings.Contains(html, "<script") || strings.Contains(html, "onclick") {
		t.Errorf("content_html not sanitized: %q", html)
	}
}

func TestFeedKind(t *testing.T) {
	s := NewTest(t)
	ctx := context.Background()
	alice, _ := s.CreateUser(ctx, models.User{Username: "alice", PasswordHash: "h"})
	inbox, _ := s.EnsureInbox(ctx, alice.ID)
	rss, _ := s.UpsertFeed(ctx, models.Feed{URL: "https://x.test/feed", Title: "X"})

	if k, err := s.FeedKind(ctx, inbox.FeedID); err != nil || k != "email" {
		t.Errorf("inbox feed kind = %q err=%v, want email", k, err)
	}
	if k, err := s.FeedKind(ctx, rss.ID); err != nil || k != "rss" {
		t.Errorf("rss feed kind = %q err=%v, want rss", k, err)
	}
	if _, err := s.FeedKind(ctx, 9999); err == nil {
		t.Error("missing feed: want error")
	}
}
