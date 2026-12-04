package api

import (
	"net/http"
	"testing"

	"github.com/brandonhon/ember/internal/auth"
)

// A registered passkey is a durable credential that survives a password
// change, so enrolling one must re-check the current password — otherwise a
// stolen session converts itself into permanent account access. The check
// shares the login backoff like the other re-auth endpoints.
func TestPasskeyRegisterBegin_RequiresReauth(t *testing.T) {
	h := newHarnessWith(t, func(d *Dependencies) {
		frozenClock(d)
		wa, err := auth.NewWebAuthn(d.Store, "https://reader.example.com", "Ember")
		if err != nil {
			t.Fatal(err)
		}
		d.WebAuthn = wa
	})
	h.seedUser(t, "alice", "correct-horse", false)
	cl := h.login(t, "alice", "correct-horse")
	begin := h.srv.URL + "/api/me/passkeys/register/begin"

	if code, _ := reauthAttempt(t, cl, http.MethodPost, begin,
		map[string]string{"current_password": "correct-horse"}); code != http.StatusOK {
		t.Fatalf("begin with correct password = %d, want 200", code)
	}

	// Missing and wrong passwords are both misses toward the shared backoff.
	for i := 0; i < auth.LoginFreeAttempts; i++ {
		body := map[string]string{"current_password": "wrong"}
		if i == 0 {
			body = map[string]string{}
		}
		if code, _ := reauthAttempt(t, cl, http.MethodPost, begin, body); code != http.StatusUnauthorized {
			t.Fatalf("begin miss %d = %d, want 401", i+1, code)
		}
	}
	if code, _ := reauthAttempt(t, cl, http.MethodPost, begin,
		map[string]string{"current_password": "correct-horse"}); code != http.StatusTooManyRequests {
		t.Fatalf("begin during backoff = %d, want 429", code)
	}
}
