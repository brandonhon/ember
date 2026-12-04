package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"sync/atomic"
	"testing"

	"github.com/brandonhon/ember/internal/feed"
	"github.com/brandonhon/ember/internal/models"
	"github.com/brandonhon/ember/internal/ttrss"
	"github.com/brandonhon/ember/internal/urlcheck"
)

// withTTRSS wires the TT-RSS service the way main.go does: the SSRF validator
// and guarded transport both follow d.AllowPrivateURLs.
func withTTRSS(allowPrivate bool) func(*Dependencies) {
	return func(d *Dependencies) {
		d.AllowPrivateURLs = allowPrivate
		tt := ttrss.NewService(d.Store)
		tt.AllowPrivateURLs = allowPrivate
		tt.ValidateURL = func(ctx context.Context, raw string) error {
			return urlcheck.Check(ctx, raw, allowPrivate)
		}
		d.TTRSS = tt
	}
}

const ttrssExportFixture = `<articles schema-version="143">
  <article>
    <guid><![CDATA[guid-1]]></guid>
    <title><![CDATA[First starred]]></title>
    <content><![CDATA[<p>Body one</p>]]></content>
    <link><![CDATA[https://example.com/one]]></link>
    <updated>2021-05-01 13:45:00</updated>
  </article>
  <article>
    <guid><![CDATA[guid-2]]></guid>
    <title><![CDATA[Second]]></title>
    <content><![CDATA[<p>Body two</p>]]></content>
    <link><![CDATA[https://example.com/two]]></link>
    <updated>2020-01-02 00:00:00</updated>
  </article>
  <article>
    <guid></guid>
    <title><![CDATA[No guid no link]]></title>
    <link></link>
  </article>
</articles>`

func postMultipart(t *testing.T, c *http.Client, url, field string, data []byte, dst any) int {
	t.Helper()
	body, ctype := makeMultipart(field, "export.xml", data)
	req, _ := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
	req.Header.Set("Content-Type", ctype)
	echoCSRF(c, url, req)
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if dst != nil {
		_ = json.NewDecoder(resp.Body).Decode(dst)
	}
	return resp.StatusCode
}

func starredTitles(t *testing.T, h *harness, c *http.Client) []string {
	t.Helper()
	var list struct {
		Data []models.ArticleView `json:"data"`
	}
	if code := get(t, c, h.srv.URL+"/api/articles?view=starred&all=1", &list); code != http.StatusOK {
		t.Fatalf("list starred = %d", code)
	}
	var out []string
	for _, a := range list.Data {
		out = append(out, a.Title)
	}
	sort.Strings(out)
	return out
}

func TestTTRSSImport_FileUpload(t *testing.T) {
	t.Run("unconfigured", func(t *testing.T) {
		h := newHarness(t)
		h.seedUser(t, "alice", "p", false)
		c := h.login(t, "alice", "p")
		if code := postMultipart(t, c, h.srv.URL+"/api/feeds/import-ttrss", "file", []byte(ttrssExportFixture), nil); code != http.StatusServiceUnavailable {
			t.Errorf("import without service = %d, want 503", code)
		}
	})

	h := newHarnessWith(t, withTTRSS(true))
	h.seedUser(t, "alice", "p", false)
	h.seedUser(t, "bob", "p", false)
	ac := h.login(t, "alice", "p")
	bc := h.login(t, "bob", "p")
	url := h.srv.URL + "/api/feeds/import-ttrss"

	if code := postMultipart(t, ac, url, "wrong", []byte(ttrssExportFixture), nil); code != http.StatusBadRequest {
		t.Errorf("missing 'file' part = %d, want 400", code)
	}
	if code := postMultipart(t, ac, url, "file", []byte("<articles><article><guid>x</guid"), nil); code != http.StatusBadRequest {
		t.Errorf("malformed XML = %d, want 400", code)
	}

	var res struct {
		Data ttrss.Result `json:"data"`
	}
	if code := postMultipart(t, ac, url, "file", []byte(ttrssExportFixture), &res); code != http.StatusOK {
		t.Fatalf("import = %d", code)
	}
	if res.Data.Total != 3 || res.Data.Imported != 2 || res.Data.Skipped != 1 {
		t.Errorf("result = %+v, want total=3 imported=2 skipped=1", res.Data)
	}
	if got := starredTitles(t, h, ac); len(got) != 2 || got[0] != "First starred" || got[1] != "Second" {
		t.Errorf("alice starred = %v", got)
	}
	if got := starredTitles(t, h, bc); len(got) != 0 {
		t.Errorf("bob sees alice's import: %v", got)
	}
}

// fakeTTRSSAPI serves the subset of the TT-RSS JSON API the starred/archived
// pull uses, over TLS (the importer upgrades http:// to https://). Records
// whether it was hit at all.
func fakeTTRSSAPI(t *testing.T) (*httptest.Server, *atomic.Int64) {
	t.Helper()
	var hits atomic.Int64
	env := func(w http.ResponseWriter, content any) {
		b, _ := json.Marshal(content)
		_, _ = fmt.Fprintf(w, `{"seq":0,"status":0,"content":%s}`, b)
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		switch req["op"] {
		case "login":
			if req["user"] != "alice" || req["password"] != "pw" {
				_, _ = fmt.Fprint(w, `{"seq":0,"status":1,"content":{"error":"LOGIN_ERROR"}}`)
				return
			}
			env(w, map[string]any{"session_id": "s1"})
		case "getHeadlines":
			var items []map[string]any
			if skip, _ := req["skip"].(float64); skip == 0 && req["feed_id"] == "-1" {
				items = []map[string]any{{
					"title": "Remote star", "link": "https://example.com/r1",
					"content": "<p>r1</p>", "updated": 1717459200,
				}}
			}
			env(w, items)
		default:
			env(w, map[string]any{"status": "OK"})
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

func TestTTRSSAPIImport(t *testing.T) {
	srv, _ := fakeTTRSSAPI(t)
	h := newHarnessWith(t, func(d *Dependencies) {
		withTTRSS(true)(d)
		// The service's own test seam: trust the httptest certificate.
		d.TTRSS.HTTPClient = srv.Client()
	})
	h.seedUser(t, "alice", "p", false)
	ac := h.login(t, "alice", "p")
	url := h.srv.URL + "/api/feeds/import-ttrss-api"

	if code := post(t, ac, url, map[string]any{"url": srv.URL}, nil); code != http.StatusBadRequest {
		t.Errorf("missing username = %d, want 400", code)
	}
	var e struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if code := post(t, ac, url, map[string]any{"url": srv.URL, "username": "alice", "password": "wrong", "import_starred": true}, &e); code != http.StatusBadGateway || e.Error.Code != "import_failed" {
		t.Errorf("bad credentials = %d %+v, want 502 import_failed", code, e.Error)
	}

	var res struct {
		Data ttrss.Result `json:"data"`
	}
	if code := post(t, ac, url, map[string]any{"url": srv.URL, "username": "alice", "password": "pw", "import_starred": true}, &res); code != http.StatusOK {
		t.Fatalf("api import = %d", code)
	}
	if res.Data.Imported != 1 || res.Data.Feeds != 0 {
		t.Errorf("result = %+v, want imported=1, no feeds (starred only)", res.Data)
	}
	if got := starredTitles(t, h, ac); len(got) != 1 || got[0] != "Remote star" {
		t.Errorf("starred after api import = %v", got)
	}
}

// With private URLs disallowed the loopback TT-RSS server is refused before
// any request reaches it.
func TestTTRSSAPIImport_SSRFBlocked(t *testing.T) {
	srv, hits := fakeTTRSSAPI(t)
	h := newHarnessWith(t, func(d *Dependencies) {
		withTTRSS(false)(d)
		d.TTRSS.HTTPClient = srv.Client() // would connect if the validator let it
	})
	h.seedUser(t, "alice", "p", false)
	ac := h.login(t, "alice", "p")
	if code := post(t, ac, h.srv.URL+"/api/feeds/import-ttrss-api",
		map[string]any{"url": srv.URL, "username": "alice", "password": "pw"}, nil); code != http.StatusBadGateway {
		t.Errorf("loopback target = %d, want 502", code)
	}
	if n := hits.Load(); n != 0 {
		t.Errorf("fake TT-RSS received %d requests despite SSRF block", n)
	}
}

func TestTTRSSAPIImport_Unconfigured(t *testing.T) {
	h := newHarness(t)
	h.seedUser(t, "alice", "p", false)
	ac := h.login(t, "alice", "p")
	if code := post(t, ac, h.srv.URL+"/api/feeds/import-ttrss-api",
		map[string]any{"url": "https://x.test", "username": "a"}, nil); code != http.StatusServiceUnavailable {
		t.Errorf("unconfigured = %d, want 503", code)
	}
}

func TestResummarizeFeed_OwnFeedOnly(t *testing.T) {
	h := newHarness(t)
	alice := h.seedUser(t, "alice", "p", false)
	bob := h.seedUser(t, "bob", "p", false)
	ac := h.login(t, "alice", "p")
	bc := h.login(t, "bob", "p")
	ctx := context.Background()

	f, _ := h.store.UpsertFeed(ctx, models.Feed{URL: "https://x.test/feed", Title: "X"})
	sub, _ := h.store.Subscribe(ctx, models.Subscription{UserID: alice.ID, FeedID: f.ID})
	other, _ := h.store.UpsertFeed(ctx, models.Feed{URL: "https://y.test/feed", Title: "Y"})
	_, _ = h.store.Subscribe(ctx, models.Subscription{UserID: bob.ID, FeedID: other.ID})

	skipped, _, _ := h.store.UpsertArticle(ctx, models.Article{FeedID: f.ID, GUID: "s", Title: "s", ContentHash: "s", SummaryModel: "skipped"})
	_, _, _ = h.store.UpsertArticle(ctx, models.Article{FeedID: f.ID, GUID: "d", Title: "d", ContentHash: "d", SummaryModel: "llama3"})
	_, _, _ = h.store.UpsertArticle(ctx, models.Article{FeedID: other.ID, GUID: "o", Title: "o", ContentHash: "o", SummaryModel: "skipped"})

	url := fmt.Sprintf("%s/api/feeds/%d/resummarize", h.srv.URL, sub.ID)
	if code := post(t, bc, url, nil, nil); code != http.StatusNotFound {
		t.Errorf("bob resummarize alice's feed = %d, want 404", code)
	}
	if n := len(h.enqueued()); n != 0 {
		t.Fatalf("enqueued %d after foreign attempt, want 0", n)
	}

	var got struct {
		Data struct {
			Reset    int `json:"reset"`
			Enqueued int `json:"enqueued"`
		} `json:"data"`
	}
	if code := post(t, ac, url, nil, &got); code != http.StatusOK {
		t.Fatalf("resummarize = %d", code)
	}
	if got.Data.Reset != 1 || got.Data.Enqueued != 1 {
		t.Errorf("resummarize = %+v, want reset=1 enqueued=1", got.Data)
	}
	if q := h.enqueued(); len(q) != 1 || q[0] != skipped.ID {
		t.Errorf("enqueued = %v, want [%d]", q, skipped.ID)
	}
	a, _ := h.store.GetArticle(ctx, skipped.ID)
	if a.SummaryModel != "" {
		t.Errorf("skipped article summary_model = %q, want cleared", a.SummaryModel)
	}
}

func TestResummarizeAll_AdminOnly(t *testing.T) {
	h := newHarness(t)
	h.seedUser(t, "root", "p", true)
	h.seedUser(t, "alice", "p", false)
	ctx := context.Background()
	f, _ := h.store.UpsertFeed(ctx, models.Feed{URL: "https://x.test/feed", Title: "X"})
	a1, _, _ := h.store.UpsertArticle(ctx, models.Article{FeedID: f.ID, GUID: "1", Title: "1", ContentHash: "1", SummaryModel: "llama3"})
	a2, _, _ := h.store.UpsertArticle(ctx, models.Article{FeedID: f.ID, GUID: "2", Title: "2", ContentHash: "2", SummaryModel: "skipped"})
	_, _, _ = h.store.UpsertArticle(ctx, models.Article{FeedID: f.ID, GUID: "3", Title: "3", ContentHash: "3", SummaryModel: "excluded"})

	if code := post(t, h.login(t, "alice", "p"), h.srv.URL+"/api/feeds/resummarize-all", nil, nil); code != http.StatusForbidden {
		t.Errorf("non-admin = %d, want 403", code)
	}
	if n := len(h.enqueued()); n != 0 {
		t.Fatalf("enqueued %d after forbidden call", n)
	}

	var got struct {
		Data struct {
			Reset    int `json:"reset"`
			Enqueued int `json:"enqueued"`
		} `json:"data"`
	}
	if code := post(t, h.login(t, "root", "p"), h.srv.URL+"/api/feeds/resummarize-all", nil, &got); code != http.StatusOK {
		t.Fatalf("admin = %d", code)
	}
	if got.Data.Reset != 2 || got.Data.Enqueued != 2 {
		t.Errorf("resummarize-all = %+v, want 2/2 (excluded left alone)", got.Data)
	}
	q := h.enqueued()
	sort.Slice(q, func(i, j int) bool { return q[i] < q[j] })
	if len(q) != 2 || q[0] != a1.ID || q[1] != a2.ID {
		t.Errorf("enqueued = %v, want [%d %d]", q, a1.ID, a2.ID)
	}
}

// trustTestServer makes the next GuardedTransport clone (which copies
// http.DefaultTransport) trust srv's self-signed certificate. Discovery always
// upgrades to https:// and has no client seam, so this is the narrowest hook.
// Safe because this package's tests don't run in parallel.
func trustTestServer(t *testing.T, srv *httptest.Server) {
	t.Helper()
	orig := http.DefaultTransport
	tr := orig.(*http.Transport).Clone()
	tr.TLSClientConfig = srv.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	http.DefaultTransport = tr
	t.Cleanup(func() { http.DefaultTransport = orig })
}

func TestDiscoverFeeds(t *testing.T) {
	site := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html")
			_, _ = fmt.Fprint(w, `<html><head>
<link rel="alternate" type="application/rss+xml" title="Main" href="/rss.xml">
<link rel="alternate" type="application/atom+xml" title="Comments" href="/atom.xml">
</head><body></body></html>`)
		case "/plain":
			w.Header().Set("Content-Type", "text/html")
			_, _ = fmt.Fprint(w, `<html><body>nothing here</body></html>`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(site.Close)
	trustTestServer(t, site)

	h := newHarness(t) // AllowPrivateURLs=true so loopback is reachable
	h.seedUser(t, "alice", "p", false)
	c := h.login(t, "alice", "p")
	url := h.srv.URL + "/api/feeds/discover"

	var got struct {
		Data struct {
			Feeds []feed.Discovered `json:"feeds"`
		} `json:"data"`
	}
	if code := post(t, c, url, map[string]string{"url": site.URL + "/"}, &got); code != http.StatusOK {
		t.Fatalf("discover = %d", code)
	}
	if len(got.Data.Feeds) != 2 ||
		got.Data.Feeds[0] != (feed.Discovered{URL: site.URL + "/rss.xml", Title: "Main", Type: "rss"}) ||
		got.Data.Feeds[1] != (feed.Discovered{URL: site.URL + "/atom.xml", Title: "Comments", Type: "atom"}) {
		t.Errorf("discovered = %+v", got.Data.Feeds)
	}

	var raw json.RawMessage
	if code := post(t, c, url, map[string]string{"url": site.URL + "/plain"}, &raw); code != http.StatusOK {
		t.Fatalf("discover plain = %d", code)
	}
	if string(raw) == "" || !bytes.Contains(raw, []byte(`"feeds":[]`)) {
		t.Errorf("no-feed page body = %s, want feeds:[]", raw)
	}
	if code := post(t, c, url, map[string]string{"url": ""}, nil); code != http.StatusBadRequest {
		t.Errorf("empty url = %d, want 400", code)
	}
	dead := httptest.NewTLSServer(http.NotFoundHandler())
	deadURL := dead.URL
	dead.Close()
	if code := post(t, c, url, map[string]string{"url": deadURL + "/"}, nil); code != http.StatusBadGateway {
		t.Errorf("unreachable site = %d, want 502", code)
	}
}

func TestDiscoverFeeds_SSRFBlocked(t *testing.T) {
	h := newHarnessWith(t, func(d *Dependencies) { d.AllowPrivateURLs = false })
	h.seedUser(t, "alice", "p", false)
	c := h.login(t, "alice", "p")
	if code := post(t, c, h.srv.URL+"/api/feeds/discover",
		map[string]string{"url": "http://169.254.169.254/"}, nil); code != http.StatusBadRequest {
		t.Errorf("metadata IP = %d, want 400", code)
	}
}
