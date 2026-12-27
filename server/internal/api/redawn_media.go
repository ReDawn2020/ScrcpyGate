package api

import (
	"io"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const galleryRoot = "api/v1/backgrounds"
const galleryLimit = 200 << 20

var galleryItem = regexp.MustCompile(`^api/v1/backgrounds/[a-f0-9]{32}$`)

// The native gallery is installation-wide. Authorize the administrator separately
// from panelSelection: the upload's name is a filename, not an instance selector.
func (s *Server) redawnGallery(w http.ResponseWriter, r *http.Request, name string, v runtimeSettings, configErr error) {
	u := current(r)
	if u.Role != "admin" || !s.panelAccount(u, "") || !s.sessionValid(u) || configErr != nil || !v.enabled || v.keyFailed || !v.configured() {
		fail(w, 403, "gallery access denied")
		return
	}
	upload := name == galleryRoot
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || upload && (r.Method != "POST" || r.Header.Get("Origin") == "") || !upload && r.Method != "GET" && r.Method != "HEAD" {
		fail(w, 403, "invalid gallery operation")
		return
	}
	params := url.Values{}
	var body io.Reader
	token := query.Get("token")
	if upload {
		// authorize middleware already requires Gate CSRF or the isolated origin.
		if r.ContentLength < 1 || r.ContentLength > galleryLimit {
			fail(w, 413, "invalid gallery size")
			return
		}
		params.Set("name", query.Get("name"))
		params.Set("mime", query.Get("mime"))
		body = http.MaxBytesReader(w, r.Body, galleryLimit)
		token = ""
	}
	if bearer, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
		token = bearer
	}
	if token == "" || len(token) > 512 || strings.ContainsAny(token, "\r\n \t") {
		fail(w, 403, "missing gallery ticket")
		return
	}
	transport, err := v.client.Transport(r.Context())
	if err != nil {
		fail(w, 502, "gallery unavailable")
		return
	}
	defer transport.CloseIdleConnections()
	client := http.Client{Transport: transport, Timeout: 5 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	target := v.client.Base + (&url.URL{Path: "/" + name, RawQuery: params.Encode()}).String()
	req, err := http.NewRequestWithContext(r.Context(), r.Method, target, body)
	if err != nil {
		fail(w, 400, "invalid media")
		return
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept-Encoding", "identity")
	if upload {
		req.ContentLength = r.ContentLength
		req.Header.Set("Origin", v.client.Base)
		req.Header.Set("Content-Type", params.Get("mime"))
	} else {
		for _, key := range []string{"Range", "If-Range"} {
			if val := r.Header.Get(key); val != "" {
				req.Header.Set(key, val)
			}
		}
	}
	resp, err := client.Do(req)
	if err != nil {
		fail(w, 502, "gallery unavailable")
		return
	}
	defer resp.Body.Close()
	typ, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if resp.StatusCode >= 400 && resp.StatusCode < 500 {
		fail(w, resp.StatusCode, "gallery request rejected")
		return
	}
	if resp.StatusCode != 200 && (upload || resp.StatusCode != 206) || resp.ContentLength > galleryLimit || resp.Header.Get("Content-Encoding") != "" {
		fail(w, 502, "invalid gallery response")
		return
	}
	switch typ {
	case "image/jpeg", "image/png", "image/webp", "image/avif", "image/gif", "video/mp4", "video/webm", "application/json":
	default:
		fail(w, 502, "invalid gallery type")
		return
	}
	if upload != (typ == "application/json") || !s.sessionValid(u) {
		fail(w, 403, "gallery access denied")
		return
	}
	w.Header().Set("Content-Type", typ)
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	for _, key := range []string{"Content-Length", "Content-Range", "Accept-Ranges", "ETag", "Last-Modified"} {
		if val := resp.Header.Get(key); val != "" {
			w.Header().Set(key, val)
		}
	}
	w.WriteHeader(resp.StatusCode)
	if r.Method != "HEAD" {
		io.Copy(w, io.LimitReader(resp.Body, galleryLimit))
	}
}
