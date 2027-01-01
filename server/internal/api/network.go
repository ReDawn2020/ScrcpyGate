package api

import (
	"database/sql"
	"encoding/json/v2"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"strings"

	"github.com/Ange-Katrina/ScrcpyGate/server/internal/alas"
)

const networkKey = "network_access_v1"

type networkPeer struct {
	ip                netip.Addr
	https, incomplete bool
}

func (p networkPeer) scheme() string {
	if p.https {
		return "https"
	}
	return "http"
}

func (p networkPeer) scope() string {
	switch {
	case p.ip.IsLoopback():
		return "local"
	case p.ip.IsPrivate():
		return "lan"
	default:
		return "public"
	}
}

func scopeRank(scope string) int {
	return slices.Index([]string{"none", "local", "lan", "public"}, scope)
}

// A nil snapshot means the administrator has never saved a policy. Keep the
// existing deployment boundary in that case, including the Web Crypto requirement.
type networkPolicy struct {
	Revision  int64    `json:"revision"`
	Scope     string   `json:"scope"`
	HTTP      string   `json:"http_scope"`
	Allowlist []string `json:"allowlist"`
	ranges    []netip.Prefix
}

func sourceRange(value string) (netip.Prefix, bool) {
	if ip, err := netip.ParseAddr(value); err == nil && ip.Zone() == "" {
		ip = ip.Unmap()
		return netip.PrefixFrom(ip, ip.BitLen()), true
	}
	p, err := netip.ParsePrefix(value)
	if err != nil || p.Addr().Is4In6() {
		return netip.Prefix{}, false
	}
	return p.Masked(), true
}

func (p *networkPolicy) compile() bool {
	if p.Revision < 1 || p.Revision > 1<<53-1 || scopeRank(p.Scope) < 1 || scopeRank(p.HTTP) < 0 ||
		scopeRank(p.HTTP) > scopeRank(p.Scope) || p.Allowlist == nil || len(p.Allowlist) > 256 {
		return false
	}
	p.ranges = nil
	for i, raw := range p.Allowlist {
		block, ok := sourceRange(strings.TrimSpace(raw))
		if !ok {
			return false
		}
		p.Allowlist[i] = block.String()
		if block.IsSingleIP() {
			p.Allowlist[i] = block.Addr().String()
		}
		p.ranges = append(p.ranges, block)
	}
	return true
}

func (p *networkPolicy) allows(peer networkPeer) bool {
	if p == nil {
		return true
	}
	if peer.incomplete || !peer.ip.IsValid() || peer.ip.Zone() != "" {
		return false
	}
	limit := p.Scope
	if !peer.https {
		limit = p.HTTP
	}
	if scopeRank(peer.scope()) > scopeRank(limit) {
		return false
	}
	return len(p.ranges) == 0 || slices.ContainsFunc(p.ranges, func(block netip.Prefix) bool { return block.Contains(peer.ip) })
}

// Only absence, never a read error or damaged JSON, may select compatibility mode.
func (s *Server) loadNetworkPolicy() error {
	var raw []byte
	err := s.db.QueryRow("SELECT value FROM settings WHERE key=?", networkKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var policy networkPolicy
	if json.Unmarshal(raw, &policy, json.RejectUnknownMembers(true)) != nil || !policy.compile() {
		return errors.New("invalid saved network access policy")
	}
	if s.cookie != "wsid" {
		policy.HTTP = "none"
	}
	s.live.network.Store(&policy)
	return nil
}

// Publish and revoke under the same lock as WebSocket registration. A handshake
// that passed the previous boundary cannot escape the sweep by registering late.
func (h *hub) publishNetwork(policy *networkPolicy) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.network.Store(policy)
	for p, active := range h.pages {
		if !policy.allows(p.peer) {
			p.networkRevoked = true
			if active {
				h.pages[p] = false
				close(p.revoked)
			}
		}
	}
}

func (s *Server) networkAccess(w http.ResponseWriter, r *http.Request) {
	u := current(r)
	if r.Method == "GET" {
		reply(w, 200, s.networkView(u.peer, s.live.network.Load()))
		return
	}
	var draft struct {
		Revision  *int64   `json:"revision"`
		Scope     string   `json:"scope"`
		HTTP      string   `json:"http_scope"`
		Allowlist []string `json:"allowlist"`
		Confirm   bool     `json:"confirm_http"`
	}
	if !body(w, r, &draft, json.RejectUnknownMembers(true)) {
		return
	}
	policy := &networkPolicy{Revision: 1, Scope: draft.Scope, HTTP: draft.HTTP, Allowlist: draft.Allowlist}
	if draft.Revision == nil || !policy.compile() {
		fail(w, 400, "invalid network policy")
		return
	}
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	var revision int64
	if current := s.live.network.Load(); current != nil {
		revision = current.Revision
	}
	conflict := func(code string) { reply(w, 409, M{"code": code}) }
	switch {
	case *draft.Revision != revision || revision >= 1<<53-1:
		conflict("revision_conflict")
	case s.cookie != "wsid" && policy.HTTP != "none":
		conflict("secure_cookie_required")
	case scopeRank(policy.HTTP) > scopeRank("local") && !draft.Confirm:
		conflict("http_confirmation_required")
	case !policy.allows(u.peer):
		conflict("self_lockout")
	default:
		policy.Revision = revision + 1
		raw, err := json.Marshal(policy)
		if err != nil || s.db.Save(map[string]string{networkKey: string(raw)}) != nil {
			fail(w, 503, "network policy unavailable")
			return
		}
		s.live.publishNetwork(policy)
		u.action = "network_access_update"
		reply(w, 200, s.networkView(u.peer, policy))
	}
}

func (s *Server) hostRules() []string {
	base := ""
	if public, err := url.Parse(s.cfg.String("PUBLIC_BASE_URL", "")); err == nil {
		base = public.Host
	}
	return strings.Split("localhost,127.0.0.1,::1,scrcpygate,web-scrcpy,"+s.cfg.String("ALLOWED_HOSTS", "")+","+base, ",")
}

// Prefer a live, explicitly allowed address when DHCP has replaced the RTC hint.
// A container may not see the host's NIC. Never guess from Docker or VPN subnets.
func (s *Server) clientLAN() string {
	configured, _ := netip.ParseAddr(s.cfg.String("SG_RTC_LAN_IP", ""))
	if !configured.Is4() || !configured.IsPrivate() {
		return ""
	}
	allowed := make(map[netip.Addr]bool)
	for _, rule := range s.hostRules() {
		ip, err := netip.ParseAddr((&url.URL{Host: strings.TrimSpace(rule)}).Hostname())
		if err == nil && ip.Is4() && ip.IsPrivate() {
			allowed[ip] = true
		}
	}
	addrs, _ := net.InterfaceAddrs()
	var live netip.Addr
	for _, addr := range addrs {
		prefix, err := netip.ParsePrefix(addr.String())
		if err != nil || !allowed[prefix.Addr()] {
			continue
		}
		if prefix.Addr() == configured || (live.IsValid() && live != prefix.Addr()) {
			return configured.String()
		}
		live = prefix.Addr()
	}
	if live.IsValid() {
		return live.String()
	}
	return configured.String()
}

func (s *Server) originRules() []string {
	return strings.Split(s.cfg.String("ALLOWED_ORIGINS", "")+","+s.cfg.String("PUBLIC_BASE_URL", ""), ",")
}

// These lists are administrative diagnostics, not a raw dump of environment
// variables. In particular, never echo userinfo, paths, URL parameters or tokens.
func visibleRules(entries []string, kind string) []string {
	result := []string{}
	for _, raw := range entries {
		v := strings.TrimSpace(raw)
		if v == "" {
			continue
		}
		switch kind {
		case "address":
			if _, ok := sourceRange(v); !ok {
				continue
			}
		case "origin":
			u, err := url.Parse(strings.TrimRight(v, "/"))
			if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil || u.Path != "" || strings.ContainsAny(v, "%=?#;@") {
				continue
			}
			v = u.Scheme + "://" + u.Host
		case "host", "notification":
			if addr, err := netip.ParseAddr(v); err == nil && addr.Zone() == "" {
				v = addr.String()
			} else {
				u, err := url.Parse("//" + v)
				if err != nil || u.Hostname() == "" || u.Host != v || u.User != nil || strings.ContainsAny(v, "%=?#;@") || kind == "notification" && u.Port() != "" {
					continue
				}
				v = strings.ToLower(u.Hostname())
			}
		}
		if !slices.Contains(result, v) {
			result = append(result, v)
		}
	}
	return result
}

func (s *Server) networkView(peer networkPeer, policy *networkPolicy) M {
	configured, secure := policy != nil, s.cookie != "wsid"
	if !configured {
		policy = &networkPolicy{Scope: "lan", HTTP: "local", Allowlist: []string{}}
		if secure {
			policy.HTTP = "none"
		}
	}
	trusted := s.cfg.Bool("TRUST_PROXY", false)
	proxy := []string{}
	if trusted {
		proxy = visibleRules(strings.Split(s.cfg.String("TRUSTED_PROXY_IPS", "127.0.0.1,::1"), ","), "address")
	}
	hosts, cidrs := alas.AllowedTargets()
	return M{"configured": configured, "revision": policy.Revision, "scope": policy.Scope, "http_scope": policy.HTTP,
		"allowlist": policy.Allowlist, "source_ip": peer.ip.String(), "source_scope": peer.scope(), "scheme": peer.scheme(),
		"secure_cookie": secure, "trust_proxy": trusted, "allowlists": M{
			"hosts":              visibleRules(append(s.hostRules(), s.gateway.host), "host"),
			"origins":            visibleRules(append(s.originRules(), s.gateway.origin), "origin"),
			"proxy_ips":          proxy,
			"notification_hosts": visibleRules(strings.Split(os.Getenv("NOTIFICATION_ALLOWED_HOSTS"), ","), "notification"),
			"alas_hosts":         hosts, "alas_cidrs": cidrs,
		}}
}
