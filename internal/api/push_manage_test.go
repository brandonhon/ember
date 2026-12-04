package api

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/brandonhon/ember/internal/store"
)

// browserPushKeys produces a subscription keypair in the shape a real browser
// sends; webpush-go refuses to encrypt to dummy strings.
func browserPushKeys(t *testing.T) (p256dh, auth string) {
	t.Helper()
	k, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	var a [16]byte
	if _, err := rand.Read(a[:]); err != nil {
		t.Fatal(err)
	}
	enc := base64.RawURLEncoding
	return enc.EncodeToString(k.PublicKey().Bytes()), enc.EncodeToString(a[:])
}

// fakePushService stands in for a browser push service on loopback and
// answers every delivery with status.
func fakePushService(t *testing.T, status int) (*httptest.Server, *atomic.Int64) {
	t.Helper()
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_, _ = io.Copy(io.Discard, r.Body)
		w.WriteHeader(status)
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

func TestPush_DisabledEndpoints503(t *testing.T) {
	h := newHarness(t)
	h.seedUser(t, "alice", "p", false)
	c := h.login(t, "alice", "p")

	if code := get(t, c, h.srv.URL+"/api/me/push-vapid-public-key", nil); code != http.StatusServiceUnavailable {
		t.Errorf("vapid key without push = %d, want 503", code)
	}
	if code := post(t, c, h.srv.URL+"/api/me/push-subscriptions/test", nil, nil); code != http.StatusServiceUnavailable {
		t.Errorf("test push without push = %d, want 503", code)
	}
}

func TestPush_VapidKeyListAndDelete(t *testing.T) {
	h := newHarnessWith(t, withPush(true))
	alice := h.seedUser(t, "alice", "p", false)
	h.seedUser(t, "bob", "p", false)
	ac := h.login(t, "alice", "p")
	bc := h.login(t, "bob", "p")
	ctx := context.Background()

	var key struct {
		Data struct {
			PublicKey string `json:"public_key"`
		} `json:"data"`
	}
	if code := get(t, ac, h.srv.URL+"/api/me/push-vapid-public-key", &key); code != http.StatusOK {
		t.Fatalf("vapid key = %d", code)
	}
	if key.Data.PublicKey == "" || key.Data.PublicKey != h.dep.Push.PublicKey() {
		t.Errorf("public_key = %q, want the notifier's key %q", key.Data.PublicKey, h.dep.Push.PublicKey())
	}

	id, err := h.store.CreatePushSubscription(ctx, alice.ID, "https://push.example/a", "p", "a", "Firefox")
	if err != nil {
		t.Fatal(err)
	}

	var list struct {
		Data []store.PushSubscription `json:"data"`
	}
	if code := get(t, ac, h.srv.URL+"/api/me/push-subscriptions", &list); code != http.StatusOK {
		t.Fatalf("alice list = %d", code)
	}
	if len(list.Data) != 1 || list.Data[0].ID != id || list.Data[0].UserAgent != "Firefox" {
		t.Fatalf("alice list = %+v", list.Data)
	}
	if code := get(t, bc, h.srv.URL+"/api/me/push-subscriptions", &list); code != http.StatusOK || len(list.Data) != 0 {
		t.Fatalf("bob list = %d %+v, want empty", code, list.Data)
	}

	url := fmt.Sprintf("%s/api/me/push-subscriptions/%d", h.srv.URL, id)
	if code := del(t, bc, url); code != http.StatusNotFound {
		t.Errorf("bob delete alice's sub = %d, want 404", code)
	}
	if subs, _ := h.store.ListPushSubscriptions(ctx, alice.ID); len(subs) != 1 {
		t.Fatalf("alice's subs after bob's delete: %+v", subs)
	}
	if code := del(t, ac, h.srv.URL+"/api/me/push-subscriptions/nope"); code != http.StatusBadRequest {
		t.Errorf("delete bad id = %d, want 400", code)
	}
	if code := del(t, ac, url); code != http.StatusOK {
		t.Fatalf("alice delete = %d, want 200", code)
	}
	if subs, _ := h.store.ListPushSubscriptions(ctx, alice.ID); len(subs) != 0 {
		t.Fatalf("alice's subs after delete: %+v", subs)
	}
}

// The test-send fans out only to the caller's subscriptions; a 410 from the
// push service prunes the dead row.
func TestPush_TestNotification(t *testing.T) {
	h := newHarnessWith(t, withPush(true)) // loopback push service needs allowPrivate
	alice := h.seedUser(t, "alice", "p", false)
	bob := h.seedUser(t, "bob", "p", false)
	ac := h.login(t, "alice", "p")
	ctx := context.Background()

	type counts struct {
		Data struct {
			Sent    int `json:"sent"`
			Removed int `json:"removed"`
		} `json:"data"`
	}

	// No subscriptions → nothing sent.
	var got counts
	if code := post(t, ac, h.srv.URL+"/api/me/push-subscriptions/test", nil, &got); code != http.StatusOK {
		t.Fatalf("test push (no subs) = %d", code)
	}
	if got.Data.Sent != 0 || got.Data.Removed != 0 {
		t.Errorf("no subs: %+v, want 0/0", got.Data)
	}

	live, liveHits := fakePushService(t, http.StatusCreated)
	dead, deadHits := fakePushService(t, http.StatusGone)
	bobSvc, bobHits := fakePushService(t, http.StatusCreated)
	for _, s := range []struct {
		user int64
		ep   string
	}{{alice.ID, live.URL + "/ep"}, {alice.ID, dead.URL + "/ep"}, {bob.ID, bobSvc.URL + "/ep"}} {
		p, a := browserPushKeys(t)
		if _, err := h.store.CreatePushSubscription(ctx, s.user, s.ep, p, a, ""); err != nil {
			t.Fatal(err)
		}
	}

	got = counts{}
	if code := post(t, ac, h.srv.URL+"/api/me/push-subscriptions/test", nil, &got); code != http.StatusOK {
		t.Fatalf("test push = %d", code)
	}
	if got.Data.Sent != 1 || got.Data.Removed != 1 {
		t.Errorf("test push counts = %+v, want sent=1 removed=1", got.Data)
	}
	if liveHits.Load() != 1 || deadHits.Load() != 1 {
		t.Errorf("hits live=%d dead=%d, want 1/1", liveHits.Load(), deadHits.Load())
	}
	if bobHits.Load() != 0 {
		t.Errorf("bob's device received alice's test push (%d hits)", bobHits.Load())
	}
	subs, _ := h.store.ListSubscriptionsForUser(ctx, alice.ID)
	if len(subs) != 1 || subs[0].Endpoint != live.URL+"/ep" {
		t.Errorf("alice subs after 410 = %+v, want only the live one", subs)
	}
}
