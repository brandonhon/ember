package api

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/brandonhon/ember/internal/auth"
	"github.com/brandonhon/ember/internal/models"
	"github.com/brandonhon/ember/internal/store"
)

// Admins get the full projection; everyone else gets only id + username.
func TestListUsers_ProjectionByRole(t *testing.T) {
	h := newHarness(t)
	h.seedUser(t, "root", "p", true)
	alice := h.seedUser(t, "alice", "p", false)
	if err := h.store.UpdateUser(context.Background(), alice.ID, store.UpdateUserPatch{Email: strPtr("alice@example.com")}); err != nil {
		t.Fatal(err)
	}
	rc := h.login(t, "root", "p")
	ac := h.login(t, "alice", "p")

	var raw struct {
		Data []map[string]any `json:"data"`
	}
	if code := get(t, rc, h.srv.URL+"/api/users", &raw); code != http.StatusOK {
		t.Fatalf("admin list = %d", code)
	}
	if len(raw.Data) != 2 {
		t.Fatalf("admin list = %+v, want 2 users", raw.Data)
	}
	for _, u := range raw.Data {
		if _, ok := u["is_admin"]; !ok {
			t.Errorf("admin view missing is_admin: %v", u)
		}
		if _, ok := u["settings_json"]; ok {
			t.Errorf("admin view leaks settings_json: %v", u)
		}
		if u["username"] == "alice" && u["email"] != "alice@example.com" {
			t.Errorf("admin view alice email = %v", u["email"])
		}
	}

	raw.Data = nil
	if code := get(t, ac, h.srv.URL+"/api/users", &raw); code != http.StatusOK {
		t.Fatalf("user list = %d", code)
	}
	if len(raw.Data) != 2 {
		t.Fatalf("user list = %+v, want 2 users", raw.Data)
	}
	for _, u := range raw.Data {
		if len(u) != 2 || u["id"] == nil || u["username"] == nil {
			t.Errorf("non-admin view = %v, want only id + username", u)
		}
	}
}

func TestDeleteUser_AdminOnlyNotSelfDataGone(t *testing.T) {
	h := newHarness(t)
	root := h.seedUser(t, "root", "p", true)
	alice := h.seedUser(t, "alice", "p", false)
	bob := h.seedUser(t, "bob", "p", false)
	rc := h.login(t, "root", "p")
	ac := h.login(t, "alice", "p")
	ctx := context.Background()

	f, _ := h.store.UpsertFeed(ctx, models.Feed{URL: "https://x.test/feed", Title: "X"})
	_, _ = h.store.Subscribe(ctx, models.Subscription{UserID: bob.ID, FeedID: f.ID})
	_, _ = h.store.Subscribe(ctx, models.Subscription{UserID: alice.ID, FeedID: f.ID})

	bobURL := fmt.Sprintf("%s/api/users/%d", h.srv.URL, bob.ID)
	if code := del(t, ac, bobURL); code != http.StatusForbidden {
		t.Errorf("non-admin delete = %d, want 403", code)
	}
	if _, err := h.store.GetUser(ctx, bob.ID); err != nil {
		t.Fatalf("bob gone after non-admin delete: %v", err)
	}
	if code := del(t, rc, fmt.Sprintf("%s/api/users/%d", h.srv.URL, root.ID)); code != http.StatusBadRequest {
		t.Errorf("admin delete self = %d, want 400", code)
	}
	if _, err := h.store.GetUser(ctx, root.ID); err != nil {
		t.Fatalf("root gone after self-delete attempt: %v", err)
	}
	if code := del(t, rc, h.srv.URL+"/api/users/0"); code != http.StatusBadRequest {
		t.Errorf("delete id 0 = %d, want 400", code)
	}
	if code := del(t, rc, h.srv.URL+"/api/users/9999"); code != http.StatusNotFound {
		t.Errorf("delete missing = %d, want 404", code)
	}

	if code := del(t, rc, bobURL); code != http.StatusOK {
		t.Fatalf("admin delete bob = %d, want 200", code)
	}
	if _, err := h.store.GetUser(ctx, bob.ID); err == nil {
		t.Error("bob still exists after delete")
	}
	var n int
	_ = h.store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM subscriptions WHERE user_id = ?`, bob.ID).Scan(&n)
	if n != 0 {
		t.Errorf("bob has %d subscriptions after delete, want 0", n)
	}
	_ = h.store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM subscriptions WHERE user_id = ?`, alice.ID).Scan(&n)
	if n != 1 {
		t.Errorf("alice has %d subscriptions after bob's delete, want 1", n)
	}
}

func TestSessionTTL_GetSetBoundsAdminOnly(t *testing.T) {
	h := newHarness(t)
	h.seedUser(t, "root", "p", true)
	h.seedUser(t, "alice", "p", false)
	rc := h.login(t, "root", "p")
	ac := h.login(t, "alice", "p")

	var got struct {
		Data sessionTTLResponse `json:"data"`
	}
	if code := get(t, rc, h.srv.URL+"/api/admin/session", &got); code != http.StatusOK {
		t.Fatalf("GET session = %d", code)
	}
	if got.Data.Source != "default" || got.Data.TTLSeconds != int64(h.auth.EffectiveSessionTTL().Seconds()) {
		t.Errorf("initial = %+v, want source=default and the auth TTL", got.Data)
	}

	if code := get(t, ac, h.srv.URL+"/api/admin/session", nil); code != http.StatusForbidden {
		t.Errorf("non-admin GET = %d, want 403", code)
	}
	if code := post(t, ac, h.srv.URL+"/api/admin/session/ttl", map[string]int64{"ttl_seconds": 7200}, nil); code != http.StatusForbidden {
		t.Errorf("non-admin set = %d, want 403", code)
	}

	minS := int64(auth.MinSessionTTL / time.Second)
	maxS := int64(auth.MaxSessionTTL / time.Second)
	for _, bad := range []int64{0, minS - 1, maxS + 1} {
		if code := post(t, rc, h.srv.URL+"/api/admin/session/ttl", map[string]int64{"ttl_seconds": bad}, nil); code != http.StatusBadRequest {
			t.Errorf("set ttl=%d = %d, want 400", bad, code)
		}
	}
	if v, _ := h.store.GetAppSetting(context.Background(), keySessionTTL); v != "" {
		t.Fatalf("rejected values persisted: %q", v)
	}

	want := minS
	if code := post(t, rc, h.srv.URL+"/api/admin/session/ttl", map[string]int64{"ttl_seconds": want}, &got); code != http.StatusOK {
		t.Fatalf("set ttl=%d = %d", want, code)
	}
	if got.Data.TTLSeconds != want || got.Data.Source != "admin" {
		t.Errorf("set response = %+v", got.Data)
	}
	if h.auth.EffectiveSessionTTL() != auth.MinSessionTTL {
		t.Errorf("auth TTL = %v, want %v applied live", h.auth.EffectiveSessionTTL(), auth.MinSessionTTL)
	}
	if v, _ := h.store.GetAppSetting(context.Background(), keySessionTTL); v != strconv.FormatInt(want, 10) {
		t.Errorf("persisted = %q, want %d", v, want)
	}
	get(t, rc, h.srv.URL+"/api/admin/session", &got)
	if got.Data.Source != "admin" || got.Data.TTLSeconds != want {
		t.Errorf("GET after set = %+v", got.Data)
	}
}

type fakeMetrics map[string]int64

func (f fakeMetrics) MetricsSnapshot() map[string]int64 { return f }

func metricsBody(t *testing.T, c *http.Client, url string) (int, string) {
	t.Helper()
	resp, err := c.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func TestMetrics_AdminOnlyPrometheusText(t *testing.T) {
	h := newHarnessWith(t, func(d *Dependencies) {
		d.Metrics = fakeMetrics{"Polls": 3, "Errors": 1}
	})
	h.seedUser(t, "root", "p", true)
	h.seedUser(t, "alice", "p", false)

	anonJar, _ := newJar()
	if code, _ := metricsBody(t, h.newClient(anonJar), h.srv.URL+"/metrics"); code != http.StatusUnauthorized {
		t.Errorf("anon /metrics = %d, want 401", code)
	}
	if code, _ := metricsBody(t, h.login(t, "alice", "p"), h.srv.URL+"/metrics"); code != http.StatusForbidden {
		t.Errorf("non-admin /metrics = %d, want 403", code)
	}

	code, body := metricsBody(t, h.login(t, "root", "p"), h.srv.URL+"/metrics")
	if code != http.StatusOK {
		t.Fatalf("admin /metrics = %d", code)
	}
	for _, want := range []string{
		"# TYPE ember_build_info gauge",
		"ember_build_info{version=",
		"# TYPE ember_errors counter\nember_errors 1\n",
		"# TYPE ember_polls counter\nember_polls 3\n",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("metrics body missing %q:\n%s", want, body)
		}
	}
	if strings.Index(body, "ember_errors") > strings.Index(body, "ember_polls") {
		t.Error("counters not emitted in sorted order")
	}
}

func TestMetrics_NilSnapshotterStillEmitsBuildInfo(t *testing.T) {
	h := newHarness(t)
	h.seedUser(t, "root", "p", true)
	code, body := metricsBody(t, h.login(t, "root", "p"), h.srv.URL+"/metrics")
	if code != http.StatusOK || !strings.Contains(body, "ember_build_info{version=") {
		t.Errorf("/metrics without snapshotter = %d %q", code, body)
	}
	if strings.Contains(body, "counter") {
		t.Errorf("unexpected counters without a snapshotter: %q", body)
	}
}

func TestGetStats_ScopedToCaller(t *testing.T) {
	h := newHarness(t)
	alice := h.seedUser(t, "alice", "p", false)
	h.seedUser(t, "bob", "p", false)
	ac := h.login(t, "alice", "p")
	bc := h.login(t, "bob", "p")
	ctx := context.Background()

	f, _ := h.store.UpsertFeed(ctx, models.Feed{URL: "https://x.test/feed", Title: "X"})
	_, _ = h.store.Subscribe(ctx, models.Subscription{UserID: alice.ID, FeedID: f.ID})
	a1, _, _ := h.store.UpsertArticle(ctx, models.Article{FeedID: f.ID, GUID: "1", Title: "1", ContentHash: "1", PublishedAt: time.Now().Unix()})
	a2, _, _ := h.store.UpsertArticle(ctx, models.Article{FeedID: f.ID, GUID: "2", Title: "2", ContentHash: "2", PublishedAt: time.Now().Unix()})
	_ = h.store.SetRead(ctx, alice.ID, []int64{a1.ID, a2.ID}, true)
	_ = h.store.SetStarred(ctx, alice.ID, a1.ID, true)
	_ = h.store.SetLater(ctx, alice.ID, a2.ID, true)

	var got struct {
		Data store.UserStats `json:"data"`
	}
	if code := get(t, ac, h.srv.URL+"/api/me/stats", &got); code != http.StatusOK {
		t.Fatalf("alice stats = %d", code)
	}
	s := got.Data
	if s.ArticlesReadToday != 2 || s.ArticlesReadWeek != 2 || s.StarredTotal != 1 || s.LaterTotal != 1 || s.Subscriptions != 1 {
		t.Errorf("alice stats = %+v", s)
	}
	if len(s.TopFeeds) != 1 || s.TopFeeds[0].FeedID != f.ID || s.TopFeeds[0].ReadCount != 2 {
		t.Errorf("alice top feeds = %+v", s.TopFeeds)
	}

	got = struct {
		Data store.UserStats `json:"data"`
	}{}
	if code := get(t, bc, h.srv.URL+"/api/me/stats", &got); code != http.StatusOK {
		t.Fatalf("bob stats = %d", code)
	}
	if got.Data.ArticlesReadMonth != 0 || got.Data.StarredTotal != 0 || got.Data.Subscriptions != 0 || len(got.Data.TopFeeds) != 0 {
		t.Errorf("bob stats include alice's activity: %+v", got.Data)
	}
}

func TestGetBranding_DefaultsOverridesAndAuth(t *testing.T) {
	h := newHarness(t)
	h.seedUser(t, "alice", "p", false)

	anonJar, _ := newJar()
	if code := get(t, h.newClient(anonJar), h.srv.URL+"/api/branding", nil); code != http.StatusUnauthorized {
		t.Errorf("anon branding = %d, want 401", code)
	}
	c := h.login(t, "alice", "p")
	var got struct {
		Data branding `json:"data"`
	}
	if code := get(t, c, h.srv.URL+"/api/branding", &got); code != http.StatusOK {
		t.Fatalf("branding = %d", code)
	}
	if got.Data != (branding{Name: "Ember", PageTitle: "Ember", FaviconURL: "/icon.svg"}) {
		t.Errorf("default branding = %+v", got.Data)
	}
	ctx := context.Background()
	_ = h.store.PutAppSetting(ctx, keyBrandName, "Hearth")
	_ = h.store.PutAppSetting(ctx, keyBrandFavicon, "/h.png")
	get(t, c, h.srv.URL+"/api/branding", &got)
	if got.Data != (branding{Name: "Hearth", PageTitle: "Ember", FaviconURL: "/h.png"}) {
		t.Errorf("overridden branding = %+v", got.Data)
	}
}

// captureSMTP is a minimal loopback SMTP relay that records RCPT TO
// addresses. rcptCode lets a test make the relay refuse the recipient.
type captureSMTP struct {
	mu    sync.Mutex
	rcpts []string
	data  bool
}

func startCaptureSMTP(t *testing.T, rcptCode int) (*captureSMTP, int) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	cs := &captureSMTP{}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer func() { _ = c.Close() }()
				br := bufio.NewReader(c)
				_, _ = c.Write([]byte("220 capture ESMTP\r\n"))
				inData := false
				for {
					line, err := br.ReadString('\n')
					if err != nil {
						return
					}
					if inData {
						if line == ".\r\n" {
							inData = false
							cs.mu.Lock()
							cs.data = true
							cs.mu.Unlock()
							_, _ = c.Write([]byte("250 queued\r\n"))
						}
						continue
					}
					switch up := strings.ToUpper(line); {
					case strings.HasPrefix(up, "EHLO"), strings.HasPrefix(up, "HELO"):
						_, _ = c.Write([]byte("250 capture\r\n"))
					case strings.HasPrefix(up, "RCPT TO:"):
						cs.mu.Lock()
						cs.rcpts = append(cs.rcpts, strings.TrimSpace(line[len("RCPT TO:"):]))
						cs.mu.Unlock()
						_, _ = fmt.Fprintf(c, "%d rcpt\r\n", rcptCode)
					case strings.HasPrefix(up, "DATA"):
						inData = true
						_, _ = c.Write([]byte("354 go ahead\r\n"))
					case strings.HasPrefix(up, "QUIT"):
						_, _ = c.Write([]byte("221 bye\r\n"))
						return
					default:
						_, _ = c.Write([]byte("250 ok\r\n"))
					}
				}
			}(conn)
		}
	}()
	return cs, ln.Addr().(*net.TCPAddr).Port
}

func TestTestEmail(t *testing.T) {
	type errBody struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}

	t.Run("not configured", func(t *testing.T) {
		h := newHarness(t)
		h.seedUser(t, "root", "p", true)
		c := h.login(t, "root", "p")
		var e errBody
		if code := post(t, c, h.srv.URL+"/api/admin/settings/email-test", map[string]string{"to": "x@example.com"}, &e); code != http.StatusBadRequest || e.Error.Code != "smtp_not_configured" {
			t.Errorf("unconfigured = %d %+v, want 400 smtp_not_configured", code, e.Error)
		}
	})

	t.Run("no recipient", func(t *testing.T) {
		h := newHarness(t)
		h.seedUser(t, "root", "p", true) // no email on the account
		c := h.login(t, "root", "p")
		if code := post(t, c, h.srv.URL+"/api/admin/settings/email-test", map[string]string{"to": "  "}, nil); code != http.StatusBadRequest {
			t.Errorf("blank to + no account email = %d, want 400", code)
		}
	})

	t.Run("non-admin forbidden", func(t *testing.T) {
		h := newHarness(t)
		h.seedUser(t, "alice", "p", false)
		c := h.login(t, "alice", "p")
		if code := post(t, c, h.srv.URL+"/api/admin/settings/email-test", map[string]string{"to": "x@example.com"}, nil); code != http.StatusForbidden {
			t.Errorf("non-admin = %d, want 403", code)
		}
	})

	t.Run("sends via relay, defaults to account email", func(t *testing.T) {
		cs, port := startCaptureSMTP(t, 250)
		h := newHarnessWith(t, func(d *Dependencies) {
			d.SMTPFallback = store.SMTPSettings{Host: "127.0.0.1", Port: port, From: "ember@example.com"}
		})
		root := h.seedUser(t, "root", "p", true)
		_ = h.store.UpdateUser(context.Background(), root.ID, store.UpdateUserPatch{Email: strPtr("root@example.com")})
		c := h.login(t, "root", "p")

		var got struct {
			Data struct {
				SentTo string `json:"sent_to"`
			} `json:"data"`
		}
		// Empty body → falls back to the admin's own address.
		if code := post(t, c, h.srv.URL+"/api/admin/settings/email-test", nil, &got); code != http.StatusOK {
			t.Fatalf("test email = %d", code)
		}
		if got.Data.SentTo != "root@example.com" {
			t.Errorf("sent_to = %q", got.Data.SentTo)
		}
		cs.mu.Lock()
		defer cs.mu.Unlock()
		if len(cs.rcpts) != 1 || cs.rcpts[0] != "<root@example.com>" || !cs.data {
			t.Errorf("relay saw rcpts=%v data=%v", cs.rcpts, cs.data)
		}
	})

	t.Run("relay refusal is a generic 502", func(t *testing.T) {
		_, port := startCaptureSMTP(t, 550)
		h := newHarnessWith(t, func(d *Dependencies) {
			d.SMTPFallback = store.SMTPSettings{Host: "127.0.0.1", Port: port, From: "ember@example.com"}
		})
		h.seedUser(t, "root", "p", true)
		c := h.login(t, "root", "p")
		var raw json.RawMessage
		if code := post(t, c, h.srv.URL+"/api/admin/settings/email-test", map[string]string{"to": "x@example.com"}, &raw); code != http.StatusBadGateway {
			t.Fatalf("refused = %d, want 502", code)
		}
		if strings.Contains(string(raw), "550") || strings.Contains(string(raw), "rcpt") {
			t.Errorf("relay error leaked to client: %s", raw)
		}
	})
}

func strPtr(s string) *string { return &s }
