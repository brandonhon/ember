package store

import (
	"context"
	"errors"
	"testing"

	"github.com/brandonhon/ember/internal/models"
)

// ListPushSubscriptions is per-user and never returns another account's rows;
// DeletePushSubscription refuses a foreign id with ErrNotFound and leaves the
// owner's row in place.
func TestPushSubscriptions_ListAndDeleteScopedToOwner(t *testing.T) {
	s := NewTest(t)
	ctx := context.Background()
	alice, _ := s.CreateUser(ctx, models.User{Username: "alice", PasswordHash: "h"})
	bob, _ := s.CreateUser(ctx, models.User{Username: "bob", PasswordHash: "h"})

	if subs, err := s.ListPushSubscriptions(ctx, alice.ID); err != nil || subs == nil || len(subs) != 0 {
		t.Fatalf("empty list = %#v err=%v, want non-nil empty slice", subs, err)
	}
	aid, err := s.CreatePushSubscription(ctx, alice.ID, "https://push.example/a", "p", "a", "Firefox")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreatePushSubscription(ctx, bob.ID, "https://push.example/b", "p", "a", "Chrome"); err != nil {
		t.Fatal(err)
	}

	subs, err := s.ListPushSubscriptions(ctx, alice.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(subs) != 1 || subs[0].ID != aid || subs[0].UserAgent != "Firefox" {
		t.Fatalf("alice list = %+v, want her one Firefox row", subs)
	}
	if subs[0].Endpoint != "" || subs[0].P256dh != "" || subs[0].Auth != "" {
		t.Errorf("list leaked crypto fields: %+v", subs[0])
	}

	if err := s.DeletePushSubscription(ctx, bob.ID, aid); !errors.Is(err, ErrNotFound) {
		t.Errorf("bob delete alice's sub: err=%v, want ErrNotFound", err)
	}
	if subs, _ = s.ListPushSubscriptions(ctx, alice.ID); len(subs) != 1 {
		t.Fatalf("alice subs after bob's delete: %+v, want 1", subs)
	}
	if err := s.DeletePushSubscription(ctx, alice.ID, aid); err != nil {
		t.Fatalf("owner delete: %v", err)
	}
	if subs, _ = s.ListPushSubscriptions(ctx, alice.ID); len(subs) != 0 {
		t.Fatalf("alice subs after delete: %+v", subs)
	}
	if err := s.DeletePushSubscription(ctx, alice.ID, aid); !errors.Is(err, ErrNotFound) {
		t.Errorf("second delete: err=%v, want ErrNotFound", err)
	}
	if subs, _ = s.ListPushSubscriptions(ctx, bob.ID); len(subs) != 1 {
		t.Errorf("bob's sub disturbed: %+v", subs)
	}
}

func TestDeleteSubscriptionByEndpoint(t *testing.T) {
	s := NewTest(t)
	ctx := context.Background()
	alice, _ := s.CreateUser(ctx, models.User{Username: "alice", PasswordHash: "h"})
	_, _ = s.CreatePushSubscription(ctx, alice.ID, "https://push.example/dead", "p", "a", "")
	_, _ = s.CreatePushSubscription(ctx, alice.ID, "https://push.example/live", "p", "a", "")

	if err := s.DeleteSubscriptionByEndpoint(ctx, "https://push.example/dead"); err != nil {
		t.Fatal(err)
	}
	// Unknown endpoint is a no-op, not an error.
	if err := s.DeleteSubscriptionByEndpoint(ctx, "https://push.example/unknown"); err != nil {
		t.Fatal(err)
	}
	subs, _ := s.ListSubscriptionsForUser(ctx, alice.ID)
	if len(subs) != 1 || subs[0].Endpoint != "https://push.example/live" {
		t.Fatalf("remaining subs = %+v, want only /live", subs)
	}
}
