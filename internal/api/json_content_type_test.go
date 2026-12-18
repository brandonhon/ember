package api

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/brandonhon/ember/internal/auth"
)

// Login is CSRF-exempt (there's no session to bind a token to yet), so the
// JSON Content-Type is what keeps a cross-site page from submitting it: an
// HTML form can send text/plain carrying a JSON-shaped body, but it cannot
// send application/json without a CORS preflight. A text/plain login must
// therefore be refused before the credentials are checked, or an attacker can
// sign the victim's browser into the attacker's account (login CSRF).
func TestDecodeJSON_RequiresJSONContentType(t *testing.T) {
	h := newHarness(t)
	h.seedUser(t, "mallory", "attacker-pass", false)
	body := `{"username":"mallory","password":"attacker-pass"}`

	cases := []struct {
		contentType string
		want        int
	}{
		{"text/plain", http.StatusUnsupportedMediaType},
		{"text/plain; charset=utf-8", http.StatusUnsupportedMediaType},
		{"application/x-www-form-urlencoded", http.StatusUnsupportedMediaType},
		{"multipart/form-data; boundary=x", http.StatusUnsupportedMediaType},
		{"", http.StatusUnsupportedMediaType},
		{"application/json", http.StatusOK},
		{"Application/JSON; charset=utf-8", http.StatusOK},
	}
	for _, tc := range cases {
		jar, _ := newJar()
		cl := h.newClient(jar)
		req, err := http.NewRequest(http.MethodPost, h.srv.URL+"/api/auth/login", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if tc.contentType != "" {
			req.Header.Set("Content-Type", tc.contentType)
		}
		resp, err := cl.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()

		if resp.StatusCode != tc.want {
			t.Errorf("Content-Type %q: status %d, want %d", tc.contentType, resp.StatusCode, tc.want)
		}
		gotSession := false
		for _, c := range resp.Cookies() {
			if c.Name == auth.CookieName {
				gotSession = true
			}
		}
		if wantSession := tc.want == http.StatusOK; gotSession != wantSession {
			t.Errorf("Content-Type %q: session cookie issued = %v, want %v", tc.contentType, gotSession, wantSession)
		}
	}
}
