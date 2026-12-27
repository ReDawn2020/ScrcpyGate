package alas

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

const DefaultURL = "http://127.0.0.1:22267"
const allowedNetworks = "127.0.0.0/8,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16,::1/128,fc00::/7,fe80::/10"

var errTarget = errors.New("invalid ALAS target")

type Client struct {
	Base  string
	token string
}
type Payload = map[string]any

// NormalizeURL resolves one WebUI origin. A login must never try alternate ports or schemes.
func NormalizeURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.ContainsAny(raw, "?#\\") {
		return ""
	}
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	u, e := url.Parse(raw)
	if e != nil || u.Hostname() == "" || u.User != nil || u.Path != "" && u.Path != "/" || u.Scheme != "http" && u.Scheme != "https" || strings.Contains(u.Hostname(), "%") {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	switch {
	case port != "":
		n, e := strconv.Atoi(port)
		if e != nil || n < 1 || n > 65535 {
			return ""
		}
		port = strconv.Itoa(n)
	case !strings.Contains(host, ".") || net.ParseIP(host) != nil:
		port = "22267"
	case u.Scheme == "https":
		port = "443"
	default:
		port = "80"
	}
	return u.Scheme + "://" + net.JoinHostPort(host, port)
}

func hostRules() []string {
	rules := strings.Split(os.Getenv("ALAS_ALLOWED_HOSTS"), ",")
	for i, s := range rules {
		rules[i] = strings.Trim(strings.ToLower(strings.TrimSpace(s)), "[].")
	}
	return rules
}

func networkRules() []netip.Prefix {
	raw := strings.TrimSpace(os.Getenv("ALAS_ALLOWED_CIDRS"))
	if raw == "" {
		raw = allowedNetworks
	}
	var networks []netip.Prefix
	for _, s := range strings.Split(raw, ",") {
		if strings.TrimSpace(s) == "" {
			continue
		}
		p, e := netip.ParsePrefix(strings.TrimSpace(s))
		if e != nil {
			return nil // One invalid prefix disables the entire CIDR branch.
		}
		networks = append(networks, p)
	}
	return networks
}

var hostLabel = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)

// Only expose IP literals and DNS patterns, never arbitrary environment text.
func displayableHost(rule string) bool {
	if ip, err := netip.ParseAddr(rule); err == nil {
		return ip.Zone() == ""
	}
	name := strings.TrimPrefix(rule, "*.")
	if len(rule) > 253 || strings.Trim(name, "0123456789.") == "" {
		return false
	}
	for label := range strings.SplitSeq(name, ".") {
		if !hostLabel.MatchString(label) {
			return false
		}
	}
	return true
}

// AllowedTargets reports the ALAS host overrides and IP ranges without resolving any host.
func AllowedTargets() (hosts, cidrs []string) {
	hosts, cidrs = []string{}, []string{}
	for _, rule := range hostRules() {
		if displayableHost(rule) {
			hosts = append(hosts, rule)
		}
	}
	for _, p := range networkRules() {
		cidrs = append(cidrs, p.Masked().String())
	}
	return hosts, cidrs
}

// allowed validates every resolved address before opening a pinned connection.
func allowed(host string, ips []netip.Addr) bool {
	if len(ips) == 0 {
		return false
	}
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	for _, s := range hostRules() {
		if host == s || strings.HasPrefix(s, "*.") && strings.HasSuffix(host, s[1:]) {
			return true
		}
	}
	networks := networkRules()
	for _, ip := range ips {
		if !slices.ContainsFunc(networks, func(p netip.Prefix) bool { return p.Contains(ip.Unmap()) }) {
			return false
		}
	}
	return true
}

// Transport pins the health check and WebSocket upgrade to one peer, retaining the TLS hostname.
func (c Client) Transport(ctx context.Context) (*http.Transport, error) {
	u, e := url.Parse(c.Base)
	if e != nil || u.Hostname() == "" {
		return nil, errTarget
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	ips, e := net.DefaultResolver.LookupNetIP(ctx, "ip", u.Hostname())
	if e != nil {
		return nil, e
	}
	if !allowed(u.Hostname(), ips) {
		return nil, errTarget
	}
	return &http.Transport{DisableKeepAlives: true, DisableCompression: true, ResponseHeaderTimeout: 8 * time.Second, DialContext: pinnedDialer(u.Host, u.Port(), ips)}, nil
}

// pinnedDialer tries only validated DNS answers, then binds all subsequent requests to the first reachable IP.
func pinnedDialer(host, port string, ips []netip.Addr) func(context.Context, string, string) (net.Conn, error) {
	var mu sync.Mutex
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		if host != address {
			return nil, errTarget
		}
		mu.Lock()
		defer mu.Unlock()
		ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		deadline, _ := ctx.Deadline()
		var err error
		for i, ip := range ips {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			dialer := net.Dialer{Timeout: time.Until(deadline) / time.Duration(len(ips)-i)}
			var conn net.Conn
			conn, err = dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
			if err == nil {
				ips = ips[i : i+1]
				return conn, nil
			}
		}
		return nil, err
	}
}

// Name accepts ALAS filenames without allowing a path or a template.
func Name(raw string) string {
	n := strings.TrimSuffix(strings.TrimSpace(raw), ".json")
	if n == "." || n == ".." || strings.HasPrefix(n, "template") || strings.ContainsAny(n, "/\\:*?\"<>|") || strings.IndexFunc(n, unicode.IsControl) >= 0 || utf8.RuneCountInString(n) > 120 {
		return ""
	}
	return n
}

func upstreamLimit() int64 {
	limit, e := strconv.ParseInt(os.Getenv("ALAS_UPSTREAM_RESPONSE_MAX_BYTES"), 10, 64)
	if e != nil {
		limit = 16 << 20
	}
	return max(64<<10, min(64<<20, limit))
}

// Do runs a management operation without a delayed permission callback.
func (c Client) Do(ctx context.Context, op, name, target string, data any) (Payload, int) {
	return c.Authorized(ctx, op, name, target, data, nil)
}

// Catalog exposes only names from the validated native instance list.
func (c Client) Catalog(ctx context.Context) ([]string, bool) {
	if c.Base == "" {
		return []string{}, false
	}
	rows, err := c.instances(ctx, false)
	names := make([]string, 0, len(rows))
	for _, row := range rows {
		names = append(names, textField(row, "name"))
	}
	return names, err == nil
}
