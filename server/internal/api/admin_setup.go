package api

import (
	"net/http"
	"net/netip"
	"net/url"
	"strings"

	"github.com/Ange-Katrina/ScrcpyGate/server/internal/storage"
)

// Only a direct local request can omit the setup code. Never use the proxy-derived client IP.
func setupCodeRequired(r *http.Request) bool {
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil || !peer.Addr().Unmap().IsLoopback() || isRDS(r) || hasForwardingHeaders(r) {
		return true
	}
	host := (&url.URL{Host: r.Host}).Hostname()
	ip, _ := netip.ParseAddr(host)
	return !strings.EqualFold(host, "localhost") && !ip.Unmap().IsLoopback()
}

func hasForwardingHeaders(r *http.Request) bool {
	for key := range r.Header {
		key = strings.ToLower(key)
		if key == "forwarded" || strings.HasPrefix(key, "x-forwarded-") || key == "x-real-ip" || key == "via" || key == "cf-connecting-ip" || key == "true-client-ip" {
			return true
		}
	}
	return false
}

func (s *Server) setupAdmin(w http.ResponseWriter, r *http.Request, name, password, code string) bool {
	switch s.db.CompleteAdminSetup(name, password, code, setupCodeRequired(r)) {
	case nil:
		return true
	case storage.ErrSetupClosed:
		reply(w, 409, M{"code": "SETUP_CLOSED", "message": "管理员初始化已关闭，请登录"})
	case storage.ErrSetupCode:
		reply(w, 403, M{"code": "SETUP_CODE_INVALID", "message": "初始化码无效"})
	default:
		fail(w, 503, "setup unavailable")
	}
	return false
}
