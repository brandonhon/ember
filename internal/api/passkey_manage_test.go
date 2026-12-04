package api

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/brandonhon/ember/internal/models"
)

func (h *harness) seedPasskey(t *testing.T, userID int64, cred, name string) models.Passkey {
	t.Helper()
	p, err := h.store.InsertPasskey(context.Background(), models.Passkey{
		UserID: userID, CredentialID: []byte(cred), PublicKey: []byte("pk"), AAGUID: []byte{}, Name: name,
	})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestPasskeys_ListRenameDelete(t *testing.T) {
	h := newHarness(t)
	alice := h.seedUser(t, "alice", "p", false)
	h.seedUser(t, "bob", "p", false)
	ac := h.login(t, "alice", "p")
	bc := h.login(t, "bob", "p")
	pk := h.seedPasskey(t, alice.ID, "cred-a", "laptop")

	var list struct {
		Data []passkeySummary `json:"data"`
	}
	if code := get(t, ac, h.srv.URL+"/api/me/passkeys", &list); code != http.StatusOK {
		t.Fatalf("alice list = %d", code)
	}
	if len(list.Data) != 1 || list.Data[0].ID != pk.ID || list.Data[0].Name != "laptop" {
		t.Fatalf("alice list = %+v, want her one passkey", list.Data)
	}
	if code := get(t, bc, h.srv.URL+"/api/me/passkeys", &list); code != http.StatusOK || len(list.Data) != 0 {
		t.Fatalf("bob list = %d %+v, want 200 and empty", code, list.Data)
	}

	url := fmt.Sprintf("%s/api/me/passkeys/%d", h.srv.URL, pk.ID)

	// Bob can neither rename nor delete Alice's passkey.
	if code := patch(t, bc, url, map[string]string{"name": "pwned"}, nil); code != http.StatusNotFound {
		t.Errorf("bob rename = %d, want 404", code)
	}
	if code := del(t, bc, url); code != http.StatusNotFound {
		t.Errorf("bob delete = %d, want 404", code)
	}
	pks, _ := h.store.ListPasskeys(context.Background(), alice.ID)
	if len(pks) != 1 || pks[0].Name != "laptop" {
		t.Fatalf("alice's passkeys after bob's attempts: %+v", pks)
	}

	// Malformed id and empty name are rejected before the store.
	if code := patch(t, ac, h.srv.URL+"/api/me/passkeys/abc", map[string]string{"name": "x"}, nil); code != http.StatusBadRequest {
		t.Errorf("rename bad id = %d, want 400", code)
	}
	if code := del(t, ac, h.srv.URL+"/api/me/passkeys/abc"); code != http.StatusBadRequest {
		t.Errorf("delete bad id = %d, want 400", code)
	}
	if code := patch(t, ac, url, map[string]string{"name": ""}, nil); code != http.StatusBadRequest {
		t.Errorf("rename empty name = %d, want 400", code)
	}

	if code := patch(t, ac, url, map[string]string{"name": "desktop"}, nil); code != http.StatusOK {
		t.Fatalf("alice rename = %d, want 200", code)
	}
	if pks, _ = h.store.ListPasskeys(context.Background(), alice.ID); len(pks) != 1 || pks[0].Name != "desktop" {
		t.Fatalf("after rename: %+v", pks)
	}
	if code := del(t, ac, url); code != http.StatusNoContent {
		t.Fatalf("alice delete = %d, want 204", code)
	}
	if pks, _ = h.store.ListPasskeys(context.Background(), alice.ID); len(pks) != 0 {
		t.Fatalf("after delete: %+v, want none", pks)
	}
	if code := del(t, ac, url); code != http.StatusNotFound {
		t.Errorf("delete again = %d, want 404", code)
	}
}
