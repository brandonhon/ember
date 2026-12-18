package feed

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/mmcdole/gofeed"
	"golang.org/x/net/html"

	"github.com/brandonhon/ember/internal/models"
)

// ParseResult is the normalized output of parsing a feed body.
type ParseResult struct {
	Title    string
	SiteURL  string
	Articles []models.Article
}

// Parse parses a feed body (RSS or Atom) and returns normalized articles. The
// feedID is stamped on every produced article; published_at falls back through
// updated_at; content_text is derived by stripping HTML; content_hash is a
// stable digest of (url|title|content_text).
func Parse(_ context.Context, feedID int64, body []byte, sourceURL string) (ParseResult, error) {
	if len(body) == 0 {
		return ParseResult{}, errors.New("feed: empty body")
	}
	fp := gofeed.NewParser()
	parsed, err := fp.ParseString(string(body))
	if err != nil {
		return ParseResult{}, err
	}

	base, _ := url.Parse(sourceURL)
	out := ParseResult{
		// Titles can carry HTML entities/markup (Atom type="html", entity-encoded
		// RSS) but render as plain text in the UI, not {@html} — decode here so
		// "&#8217;" doesn't surface literally. titleText handles entities + tags.
		Title:   titleText(parsed.Title),
		SiteURL: strings.TrimSpace(parsed.Link),
	}
	if base != nil && out.SiteURL != "" {
		if u, err := base.Parse(out.SiteURL); err == nil {
			out.SiteURL = u.String()
		}
	}
	// SiteURL is rendered as a link and passed on by the Fever API and OPML
	// export, so drop javascript:/data: and other non-web schemes.
	out.SiteURL = SafeHTTPURL(out.SiteURL)

	for _, it := range parsed.Items {
		a := normalizeItem(it, feedID, base)
		out.Articles = append(out.Articles, a)
	}
	return out, nil
}

func normalizeItem(it *gofeed.Item, feedID int64, base *url.URL) models.Article {
	a := models.Article{FeedID: feedID}
	a.GUID = strings.TrimSpace(it.GUID)
	if a.GUID == "" {
		a.GUID = strings.TrimSpace(it.Link)
	}
	// Decode entities/markup so titles read as plain text (see Parse above).
	a.Title = titleText(it.Title)
	// Guard the article link: it is rendered as an href ("Original" button), so
	// drop javascript:/data: and other non-web schemes. GUID fell back to the
	// raw link above, so dedup is unaffected when this clears a bad URL.
	a.URL = SafeHTTPURL(resolveLink(base, it.Link))

	switch {
	case it.Content != "":
		a.ContentHTML = it.Content
	case it.Description != "":
		a.ContentHTML = it.Description
	}
	// Feed bodies are rendered via {@html}; sanitize before deriving text and
	// storing so stored HTML is render-safe regardless of the CSP.
	a.ContentHTML = SanitizeHTML(a.ContentHTML)
	a.ContentText = HTMLToText(a.ContentHTML)

	if it.Author != nil {
		switch {
		case it.Author.Name != "":
			a.Author = it.Author.Name
		case it.Author.Email != "":
			a.Author = it.Author.Email
		}
	} else if len(it.Authors) > 0 && it.Authors[0] != nil {
		a.Author = it.Authors[0].Name
	}

	if it.PublishedParsed != nil {
		a.PublishedAt = it.PublishedParsed.Unix()
	} else if it.UpdatedParsed != nil {
		a.PublishedAt = it.UpdatedParsed.Unix()
	} else if t, err := tryParseTime(it.Published); err == nil {
		a.PublishedAt = t.Unix()
	}

	// Image: prefer itunes:image / RSS <image>, then an image enclosure, then
	// Media RSS (media:content / media:thumbnail — how most news publishers,
	// e.g. Fox/Reuters, ship the lead image), then the first <img> in the body.
	switch {
	case it.Image != nil && it.Image.URL != "":
		a.ImageURL = it.Image.URL
	case len(it.Enclosures) > 0 && strings.HasPrefix(strings.ToLower(it.Enclosures[0].Type), "image"):
		a.ImageURL = it.Enclosures[0].URL
	default:
		if u := mediaImageURL(it); u != "" {
			a.ImageURL = u
		} else {
			a.ImageURL = firstImageInHTML(a.ContentHTML)
		}
	}
	// Rendered as <img src>; allow only http(s)/data:image and drop script-y
	// schemes. firstImageInHTML pulls from already-sanitized HTML, but the
	// enclosure/itunes paths above are raw feed input.
	a.ImageURL = SafeImageURL(resolveLink(base, a.ImageURL))

	// Tags: keep up to 3 of gofeed's per-item categories, comma-joined.
	if len(it.Categories) > 0 {
		n := len(it.Categories)
		if n > 3 {
			n = 3
		}
		parts := make([]string, 0, n)
		for _, c := range it.Categories[:n] {
			c = strings.TrimSpace(c)
			if c != "" {
				parts = append(parts, c)
			}
		}
		a.Tags = strings.Join(parts, ", ")
	}

	a.ContentHash = ContentHash(a.URL, a.Title, a.ContentText)
	// Canonical URL + cluster_id for cross-feed dedup. Empty in / empty out
	// so articles without a URL (some feeds omit it) don't all hash to the
	// same value and get falsely clustered.
	a.CanonicalURL = CanonicalURL(a.URL)
	a.ClusterID = ClusterID(a.CanonicalURL)
	// Title fingerprint: secondary dedup signal for syndicated wire stories
	// that get republished under different URLs. Empty for too-short /
	// generic titles so they don't false-cluster.
	a.TitleFingerprint = TitleFingerprint(a.Title)
	return a
}

// ContentHash returns a stable SHA-256 hex digest of the article's identifying
// content. Same inputs always produce the same hash.
func ContentHash(url, title, contentText string) string {
	h := sha256.New()
	h.Write([]byte(strings.TrimSpace(url)))
	h.Write([]byte{0})
	h.Write([]byte(strings.TrimSpace(title)))
	h.Write([]byte{0})
	h.Write([]byte(strings.TrimSpace(contentText)))
	return hex.EncodeToString(h.Sum(nil))
}

func resolveLink(base *url.URL, ref string) string {
	if ref == "" {
		return ""
	}
	if base == nil {
		return ref
	}
	u, err := url.Parse(ref)
	if err != nil {
		return ref
	}
	return base.ResolveReference(u).String()
}

// titleText renders a feed or item title as plain text. gofeed has already
// decoded entities, so a title like "Vec&lt;T&gt;" arrives as "Vec<T>" and
// HTMLToText would drop "<T>" as a tag. Real markup in titles (<b>, <code>,
// <em>) uses known HTML elements, so any unknown element means the angle
// brackets are literal text and the title is kept verbatim.
func titleText(s string) string {
	doc, err := html.Parse(strings.NewReader(s))
	if err != nil {
		return HTMLToText(s)
	}
	var unknown bool
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && n.DataAtom == 0 {
			unknown = true
			return
		}
		for c := n.FirstChild; c != nil && !unknown; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	if unknown {
		return collapseWS(s)
	}
	return HTMLToText(s)
}

// HTMLToText returns a plain-text representation of an HTML fragment by
// extracting text nodes only. Exported for ingest paths that store a text
// rendering alongside the HTML body (the TT-RSS import and the email inbox);
// also used internally by the feed parser.
func HTMLToText(s string) string {
	if s == "" {
		return ""
	}
	doc, err := html.Parse(bytes.NewReader([]byte("<root>" + s + "</root>")))
	if err != nil {
		return collapseWS(s)
	}
	var buf bytes.Buffer
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.TextNode {
			buf.WriteString(n.Data)
			buf.WriteByte(' ')
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return collapseWS(buf.String())
}

var wsRe = regexp.MustCompile(`\s+`)

func collapseWS(s string) string {
	return strings.TrimSpace(wsRe.ReplaceAllString(s, " "))
}

// mediaImageURL pulls a lead image from Media RSS (media:content /
// media:thumbnail). gofeed parses these into the generic extension map rather
// than it.Image, so most news feeds (Fox, Reuters, …) that carry the article
// image only via <media:content> would otherwise come through image-less.
// media:content can also be video/audio, so non-image media is skipped.
func mediaImageURL(it *gofeed.Item) string {
	media := it.Extensions["media"]
	if media == nil {
		return ""
	}
	for _, c := range media["content"] {
		u := c.Attrs["url"]
		if u == "" {
			continue
		}
		typ := strings.ToLower(c.Attrs["type"])
		medium := strings.ToLower(c.Attrs["medium"])
		if strings.HasPrefix(typ, "video") || strings.HasPrefix(typ, "audio") || medium == "video" || medium == "audio" {
			continue
		}
		// Image-typed, medium=image, or unspecified (many feeds omit type).
		if strings.HasPrefix(typ, "image") || medium == "image" || (typ == "" && medium == "") {
			return u
		}
	}
	// media:thumbnail is always an image.
	for _, t := range media["thumbnail"] {
		if u := t.Attrs["url"]; u != "" {
			return u
		}
	}
	return ""
}

func firstImageInHTML(s string) string {
	if s == "" {
		return ""
	}
	doc, err := html.Parse(bytes.NewReader([]byte("<root>" + s + "</root>")))
	if err != nil {
		return ""
	}
	var found string
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if found != "" {
			return
		}
		if n.Type == html.ElementNode && n.Data == "img" {
			for _, a := range n.Attr {
				if strings.EqualFold(a.Key, "src") {
					found = a.Val
					return
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return found
}

var timeFormats = []string{
	time.RFC3339,
	time.RFC1123Z,
	time.RFC1123,
	"2006-01-02T15:04:05Z",
	"2006-01-02 15:04:05",
}

func tryParseTime(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, errors.New("empty")
	}
	for _, f := range timeFormats {
		if t, err := time.Parse(f, s); err == nil {
			return t, nil
		}
	}
	return time.Time{}, errors.New("no format matched")
}
