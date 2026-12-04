package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// feverAuth reports the Fever shim's `auth` value for key: 1 when it resolves
// to a user, 0 otherwise.
func feverAuth(t *testing.T, h *harness, key string) int {
	t.Helper()
	jar, _ := newJar()
	resp, err := h.newClient(jar).Post(h.srv.URL+"/fever", "application/x-www-form-urlencoded",
		strings.NewReader("api_key="+url.QueryEscape(key)))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var body struct {
		Auth int `json:"auth"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&body)
	return body.Auth
}

// meFeverKey returns the Fever key /api/me shows the signed-in client.
func meFeverKey(t *testing.T, h *harness, cl *http.Client) string {
	t.Helper()
	var me struct {
		Data meResponse `json:"data"`
	}
	if code := get(t, cl, h.srv.URL+"/api/me", &me); code != http.StatusOK {
		t.Fatalf("/api/me = %d", code)
	}
	if me.Data.FeverAPIKey == "" {
		t.Fatal("/api/me returned no fever key")
	}
	return me.Data.FeverAPIKey
}

// The Fever key is a bearer credential shown in /api/me. A password change is
// how a user evicts an intruder, so it must revoke the Fever key along with
// the sessions; otherwise anyone who once read the key keeps /fever access.
func TestFeverKey_RotatedOnPasswordChange(t *testing.T) {
	h := newHarness(t)
	h.seedUser(t, "alice", "correct-horse", false)
	cl := h.login(t, "alice", "correct-horse")
	old := meFeverKey(t, h, cl)
	if feverAuth(t, h, old) != 1 {
		t.Fatal("fresh fever key does not authenticate")
	}

	if code := post(t, cl, h.srv.URL+"/api/me/password",
		map[string]string{"old_password": "correct-horse", "new_password": "new-password-1"}, nil); code != http.StatusOK {
		t.Fatalf("password change = %d", code)
	}
	if feverAuth(t, h, old) != 0 {
		t.Error("old fever key still authenticates after password change")
	}
	if fresh := meFeverKey(t, h, cl); fresh == old || feverAuth(t, h, fresh) != 1 {
		t.Errorf("new fever key %q unusable or unchanged", fresh)
	}
}

func TestFeverKey_RotatedOnAdminPasswordReset(t *testing.T) {
	h := newHarness(t)
	h.seedUser(t, "root", "hunter22", true)
	bob := h.seedUser(t, "bob", "bob-password", false)
	admin := h.login(t, "root", "hunter22")
	old := meFeverKey(t, h, h.login(t, "bob", "bob-password"))

	if code := patch(t, admin, fmt.Sprintf("%s/api/users/%d", h.srv.URL, bob.ID),
		map[string]any{"password": "reset-password-1"}, nil); code != http.StatusOK {
		t.Fatalf("admin reset = %d", code)
	}
	if feverAuth(t, h, old) != 0 {
		t.Error("old fever key still authenticates after admin password reset")
	}
}

func TestFeverKey_RotateEndpoint(t *testing.T) {
	h := newHarness(t)
	h.seedUser(t, "alice", "correct-horse", false)
	cl := h.login(t, "alice", "correct-horse")
	old := meFeverKey(t, h, cl)
	rotate := h.srv.URL + "/api/me/fever-key/rotate"

	for _, pw := range []string{"", "wrong"} {
		if code := post(t, cl, rotate, map[string]string{"current_password": pw}, nil); code != http.StatusUnauthorized {
			t.Errorf("rotate with password %q = %d, want 401", pw, code)
		}
	}
	if meFeverKey(t, h, cl) != old {
		t.Fatal("a refused rotate changed the key")
	}

	var out struct {
		Data struct {
			FeverAPIKey string `json:"fever_api_key"`
		} `json:"data"`
	}
	if code := post(t, cl, rotate, map[string]string{"current_password": "correct-horse"}, &out); code != http.StatusOK {
		t.Fatalf("rotate = %d, want 200", code)
	}
	fresh := out.Data.FeverAPIKey
	if fresh == "" || fresh == old {
		t.Fatalf("rotate returned %q (old %q)", fresh, old)
	}
	if feverAuth(t, h, old) != 0 {
		t.Error("old key still authenticates after rotate")
	}
	if feverAuth(t, h, fresh) != 1 {
		t.Error("rotated key does not authenticate")
	}
	if meFeverKey(t, h, cl) != fresh {
		t.Error("/api/me does not show the rotated key")
	}
}
