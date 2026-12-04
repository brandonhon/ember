package api

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

type inboxResp struct {
	Data struct {
		Enabled bool   `json:"enabled"`
		Address string `json:"address"`
		FeedID  int64  `json:"feed_id"`
	} `json:"data"`
}

func TestInbox_DisabledWithoutDomain(t *testing.T) {
	h := newHarness(t)
	h.seedUser(t, "alice", "p", false)
	c := h.login(t, "alice", "p")

	var got inboxResp
	if code := get(t, c, h.srv.URL+"/api/me/inbox", &got); code != http.StatusOK {
		t.Fatalf("GET inbox = %d", code)
	}
	if got.Data.Enabled || got.Data.Address != "" {
		t.Errorf("inbox without domain = %+v, want enabled=false and no address", got.Data)
	}
	if code := post(t, c, h.srv.URL+"/api/me/inbox/rotate", nil, nil); code != http.StatusServiceUnavailable {
		t.Errorf("rotate without domain = %d, want 503", code)
	}
}

// GET provisions a per-user address on the configured domain; rotate swaps the
// handle on the same feed, and the new handle resolves to the caller.
func TestInbox_GetAndRotate(t *testing.T) {
	h := newHarnessWith(t, func(d *Dependencies) { d.EmailDomain = "mail.test" })
	alice := h.seedUser(t, "alice", "p", false)
	bob := h.seedUser(t, "bob", "p", false)
	ac := h.login(t, "alice", "p")
	bc := h.login(t, "bob", "p")
	ctx := context.Background()

	var a1, a2, b1 inboxResp
	if code := get(t, ac, h.srv.URL+"/api/me/inbox", &a1); code != http.StatusOK {
		t.Fatalf("alice GET inbox = %d", code)
	}
	if !a1.Data.Enabled || !strings.HasSuffix(a1.Data.Address, "@mail.test") || a1.Data.FeedID == 0 {
		t.Fatalf("alice inbox = %+v", a1.Data)
	}
	// Idempotent.
	get(t, ac, h.srv.URL+"/api/me/inbox", &a2)
	if a2.Data.Address != a1.Data.Address {
		t.Errorf("second GET address %q, want %q", a2.Data.Address, a1.Data.Address)
	}
	get(t, bc, h.srv.URL+"/api/me/inbox", &b1)
	if b1.Data.Address == a1.Data.Address || b1.Data.FeedID == a1.Data.FeedID {
		t.Errorf("bob shares alice's inbox: %+v vs %+v", b1.Data, a1.Data)
	}

	var rot inboxResp
	if code := post(t, ac, h.srv.URL+"/api/me/inbox/rotate", nil, &rot); code != http.StatusOK {
		t.Fatalf("rotate = %d", code)
	}
	if rot.Data.Address == a1.Data.Address || !strings.HasSuffix(rot.Data.Address, "@mail.test") {
		t.Errorf("rotated address %q, old %q", rot.Data.Address, a1.Data.Address)
	}
	if rot.Data.FeedID != a1.Data.FeedID {
		t.Errorf("rotated feed id %d, want %d", rot.Data.FeedID, a1.Data.FeedID)
	}
	handle := strings.TrimSuffix(rot.Data.Address, "@mail.test")
	uid, fid, ok, err := h.store.ResolveInbox(ctx, handle)
	if err != nil || !ok || uid != alice.ID || fid != a1.Data.FeedID {
		t.Errorf("new handle resolves to (%d,%d,%v,%v), want alice's inbox", uid, fid, ok, err)
	}
	// Bob's inbox is untouched by alice's rotate.
	var b2 inboxResp
	get(t, bc, h.srv.URL+"/api/me/inbox", &b2)
	if b2.Data.Address != b1.Data.Address {
		t.Errorf("bob's address changed after alice rotated: %q → %q", b1.Data.Address, b2.Data.Address)
	}
	if uid, _, _, _ := h.store.ResolveInbox(ctx, strings.TrimSuffix(b1.Data.Address, "@mail.test")); uid != bob.ID {
		t.Errorf("bob's handle resolves to user %d, want %d", uid, bob.ID)
	}

	// Rotate on a never-provisioned inbox provisions first rather than 404ing.
	h.seedUser(t, "carol", "p", false)
	cc := h.login(t, "carol", "p")
	if code := post(t, cc, h.srv.URL+"/api/me/inbox/rotate", nil, &rot); code != http.StatusOK || rot.Data.FeedID == 0 {
		t.Errorf("first-time rotate = %d %+v, want 200 with a feed", code, rot.Data)
	}
}
