// Package urlcheck validates outbound URLs to block SSRF attempts. Used by
// every code path that fetches a user-supplied URL: add-feed, OPML import,
// readability enrichment, and admin branding favicon writes.
//
// The check enforces two policies:
//   - Scheme allowlist: only http and https.
//   - Private-network block: any resolved address inside RFC1918, loopback,
//     link-local, CGNAT, or IPv6 ULA / link-local ranges is rejected.
//
// Both policies can be relaxed with EMBER_ALLOW_PRIVATE_URLS=1 for homelab
// users who want to subscribe to feeds on their LAN. Off by default.
package urlcheck

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// ErrPrivate is returned when the URL resolves to a private/loopback/CGNAT
// address and EMBER_ALLOW_PRIVATE_URLS is not set.
var ErrPrivate = errors.New("urlcheck: URL resolves to a private or loopback address")

// ErrScheme is returned for non-http(s) URLs.
var ErrScheme = errors.New("urlcheck: only http and https URLs are allowed")

// ErrPort is returned for URLs whose port is a well-known non-web service
// (SSH, SMTP, databases, …). A feed is always served over a web port, so
// blocking these stops the fetcher from being turned into a probe against
// services on those ports. Applied even when private URLs are allowed —
// homelab feeds still live on web ports, never on SSH/Redis/etc.
var ErrPort = errors.New("urlcheck: URL port is not allowed")

// blockedPorts is a curated subset of the WHATWG "bad ports" list, limited to
// the non-web service ports that are useful SSRF-probe targets. Keyed by the
// canonical decimal string (no leading zeros) checkPort normalizes to.
var blockedPorts = map[string]struct{}{
	"22": {}, "23": {}, "25": {}, "43": {}, "69": {}, "110": {}, "115": {},
	"119": {}, "135": {}, "137": {}, "139": {}, "143": {}, "161": {}, "179": {},
	"389": {}, "427": {}, "465": {}, "512": {}, "513": {}, "514": {}, "515": {},
	"543": {}, "544": {}, "548": {}, "554": {}, "563": {}, "587": {}, "636": {},
	"989": {}, "990": {}, "993": {}, "995": {}, "1433": {}, "1521": {}, "2049": {},
	"3306": {}, "3389": {}, "5432": {}, "5060": {}, "5061": {}, "6379": {},
	"9200": {}, "11211": {}, "27017": {},
}

// privateBlocks are the CIDRs we refuse to make outbound requests against.
// Pulled from RFC1918, RFC4193, and common metadata/loopback ranges.
var privateBlocks = mustParseCIDRs(
	"10.0.0.0/8",     // RFC1918
	"172.16.0.0/12",  // RFC1918
	"192.168.0.0/16", // RFC1918
	"127.0.0.0/8",    // loopback
	"169.254.0.0/16", // link-local + AWS/GCP metadata
	"100.64.0.0/10",  // CGNAT
	"0.0.0.0/8",      // "this network"
	"::1/128",        // loopback IPv6
	// ::/96 covers the unspecified address (::) and every IPv4-COMPATIBLE
	// address (::a.b.c.d, RFC 4291 §2.5.5.1 — deprecated but still parsed).
	// Both were bypasses: net.IP.To4() only normalizes the IPv4-MAPPED form
	// (::ffff:a.b.c.d), so ::127.0.0.1 never matched 127.0.0.0/8, and ::
	// matched nothing at all while connecting to localhost on most stacks.
	// Nothing routable lives in ::/96, so blocking the whole range is safe.
	"::/96",
	"fc00::/7",     // unique-local IPv6
	"fe80::/10",    // link-local IPv6
	"2002::/16",    // 6to4 — encodes a (possibly private) IPv4 in bits 16-47
	"64:ff9b::/96", // NAT64 well-known prefix (RFC 6052) — maps to IPv4
	// Further IPv4-embedding / tunnelling prefixes: each can carry a private
	// IPv4 to a translator or relay. (The v4-MAPPED ::ffff:0:0/96 needs no
	// entry: To4() folds it into the IPv4 checks above.)
	"64:ff9b:1::/48",  // local-use NAT64 (RFC 8215)
	"::ffff:0:0:0/96", // SIIT IPv4-translated (RFC 6145)
	"2001::/32",       // Teredo — embeds server/client IPv4
	// Never valid unicast fetch targets.
	"224.0.0.0/4",   // multicast
	"240.0.0.0/4",   // reserved, incl. 255.255.255.255 broadcast
	"198.18.0.0/15", // benchmarking (RFC 2544), often internal in practice
	"ff00::/8",      // IPv6 multicast
)

// Resolver lets tests inject a fake DNS lookup. Defaults to net.LookupIP.
type Resolver func(ctx context.Context, host string) ([]net.IP, error)

func defaultResolver(ctx context.Context, host string) ([]net.IP, error) {
	r := &net.Resolver{}
	addrs, err := r.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	out := make([]net.IP, 0, len(addrs))
	for _, a := range addrs {
		out = append(out, a.IP)
	}
	return out, nil
}

// Check returns nil when the URL is safe to fetch. When allowPrivate is true
// the private-IP check is skipped (scheme allowlist still enforced).
func Check(ctx context.Context, raw string, allowPrivate bool) error {
	return CheckWith(ctx, raw, allowPrivate, defaultResolver)
}

// CheckWith is Check with a pluggable resolver for tests.
func CheckWith(ctx context.Context, raw string, allowPrivate bool, resolve Resolver) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return fmt.Errorf("urlcheck: parse: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("%w: got %q", ErrScheme, u.Scheme)
	}
	if u.Host == "" {
		return errors.New("urlcheck: missing host")
	}
	if p := u.Port(); p != "" {
		if err := checkPort(p); err != nil {
			return err
		}
	}
	if allowPrivate {
		return nil
	}
	host := u.Hostname()
	// If the host is already a literal IP, check it directly without DNS.
	if ip := net.ParseIP(host); ip != nil {
		if isPrivate(ip) {
			return fmt.Errorf("%w: %s", ErrPrivate, ip)
		}
		return nil
	}
	ips, err := resolve(ctx, host)
	if err != nil {
		return fmt.Errorf("urlcheck: resolve %s: %w", host, err)
	}
	for _, ip := range ips {
		if isPrivate(ip) {
			return fmt.Errorf("%w: %s -> %s", ErrPrivate, host, ip)
		}
	}
	return nil
}

// DialContext returns a net.Dialer-style DialContext that re-resolves the host,
// rejects any resolved IP that fails the private-address check, and dials the
// pinned IP directly. This closes the DNS-rebinding TOCTOU window: Check
// validates the name at request time, but the stdlib HTTP stack would resolve
// again at dial time — an attacker controlling DNS could return a public IP to
// Check and a private one to the dialer. Pinning the checked IP removes the
// second lookup. allowPrivate skips the check (homelab opt-in).
func DialContext(allowPrivate bool) func(ctx context.Context, network, addr string) (net.Conn, error) {
	d := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		// Re-checked here because this is the port actually connected to:
		// redirects and callers that never ran Check still land in this dialer.
		if err := checkPort(port); err != nil {
			return nil, err
		}
		if allowPrivate {
			return d.DialContext(ctx, network, addr)
		}
		if ip := net.ParseIP(host); ip != nil {
			if isPrivate(ip) {
				return nil, fmt.Errorf("%w: %s", ErrPrivate, ip)
			}
			return d.DialContext(ctx, network, addr)
		}
		ips, err := defaultResolver(ctx, host)
		if err != nil {
			return nil, fmt.Errorf("urlcheck: resolve %s: %w", host, err)
		}
		lastErr := error(fmt.Errorf("urlcheck: no usable address for %s", host))
		for _, ip := range ips {
			if isPrivate(ip) {
				lastErr = fmt.Errorf("%w: %s -> %s", ErrPrivate, host, ip)
				continue
			}
			conn, derr := d.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
			if derr == nil {
				return conn, nil
			}
			lastErr = derr
		}
		return nil, lastErr
	}
}

// GuardedTransport returns an *http.Transport (cloned from the default so proxy,
// TLS, and timeout defaults are preserved) whose DialContext pins the resolved
// IP against the private-address check. Set it as a client's Transport to make
// the SSRF guard cover the actual connect, complementing the pre-flight Check
// and the redirect guard.
func GuardedTransport(allowPrivate bool) *http.Transport {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.DialContext = DialContext(allowPrivate)
	return tr
}

// checkPort rejects a blocked or unusable port. The port is compared as a
// number, not as the literal string: the dialer parses it numerically, so
// "025" or "00022" reach SMTP/SSH while missing a string-keyed lookup.
// Anything that isn't a decimal in 0-65535 is rejected outright.
func checkPort(p string) error {
	n, err := strconv.ParseUint(p, 10, 16)
	if err != nil {
		return fmt.Errorf("%w: %s", ErrPort, p)
	}
	if _, bad := blockedPorts[strconv.FormatUint(n, 10)]; bad {
		return fmt.Errorf("%w: %s", ErrPort, p)
	}
	return nil
}

func isPrivate(ip net.IP) bool {
	for _, b := range privateBlocks {
		if b.Contains(ip) {
			return true
		}
	}
	return false
}

func mustParseCIDRs(cidrs ...string) []*net.IPNet {
	out := make([]*net.IPNet, 0, len(cidrs))
	for _, c := range cidrs {
		_, n, err := net.ParseCIDR(c)
		if err != nil {
			panic("urlcheck: bad CIDR " + c + ": " + err.Error())
		}
		out = append(out, n)
	}
	return out
}
