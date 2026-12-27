package auth

import (
	"encoding/base64"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ange-Katrina/ScrcpyGate/server/internal/storage"
)

// browser uses the actual inline solver, retaining the full signed challenge.
func browser(t *testing.T, ch any) string {
	t.Helper()
	data, e := json.Marshal(ch)
	if e != nil {
		t.Fatal(e)
	}
	cmd := exec.Command("node", "-e", `global.self=globalThis;require('./static/shared/pow-solver.js');const challenge=JSON.parse(require('fs').readFileSync(0,'utf8'));ScrcpyGatePow.solve(challenge).then(({solution})=>process.stdout.write(btoa(JSON.stringify({challenge,solution}))));`)
	cmd.Dir = filepath.Join("..", "..", "..")
	cmd.Stdin = strings.NewReader(string(data))
	out, e := cmd.CombinedOutput()
	if e != nil {
		t.Fatal(string(out), e)
	}
	return string(out)
}

// TestEnvelope verifies binding, browser interoperability, limits, strict decoding and single consumption.
func TestEnvelope(t *testing.T) {
	s, e := storage.Open(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	t.Setenv("LOGIN_POW_PROVIDER", "removed")
	t.Setenv("LOGIN_CAPTCHA_BITS_BASE", "8")
	g, e := New(s)
	if e != nil {
		t.Fatal(e)
	}
	c, retry, e := g.Issue("127.0.0.1", "Demo", 1)
	if e != nil || retry != 0 || c.Parameters.Max != 127 || c.Provider != "builtin" {
		t.Fatal(c, retry, e)
	}
	if _, retry, e = g.Issue("127.0.0.1", "Demo", 1); e != nil || retry < 1 {
		t.Fatal("no cooldown")
	}
	proof := browser(t, c)
	if got := g.Verify(proof, "127.0.0.2", "Demo"); got != "challenge_binding_mismatch" {
		t.Fatal(got)
	}
	if got := g.Verify(proof, "127.0.0.1", "demo"); got != "challenge_binding_mismatch" {
		t.Fatal(got)
	}
	raw, _ := base64.StdEncoding.DecodeString(proof)
	for _, change := range [][2]string{{"builtin", "removed"}, {`"version":1`, `"version":1,"version":1`}, {`"purpose"`, `"Purpose"`}, {`"max_number":127`, `"max_number":128`}} {
		bad := strings.Replace(string(raw), change[0], change[1], 1)
		if g.Verify(base64.StdEncoding.EncodeToString([]byte(bad)), "127.0.0.1", "Demo") == "ok" {
			t.Fatal("accepted altered challenge")
		}
	}
	var successes atomic.Int32
	var group sync.WaitGroup
	for range 12 {
		group.Go(func() {
			if g.Verify(proof, "127.0.0.1", "Demo") == "ok" {
				successes.Add(1)
			}
		})
	}
	group.Wait()
	if successes.Load() != 1 || g.Verify(proof, "127.0.0.1", "Demo") != "challenge_reused" {
		t.Fatal(successes.Load())
	}
	c, _, e = g.Issue("ip", "Demo", 2)
	if e != nil || c.Parameters.Max != 511 {
		t.Fatal(e)
	}
	proof = browser(t, c)
	if _, e = s.Exec("UPDATE login_pow_challenges SET expires=? WHERE challenge_id=?", time.Now().Unix()-1, c.ID); e != nil {
		t.Fatal(e)
	}
	if got := g.Verify(proof, "ip", "Demo"); got != "challenge_expired" {
		t.Fatal(got)
	}
}

// TestLegacyEnvelope pins a v1 proof across an upgrade, independent of the current issuer.
func TestLegacyEnvelope(t *testing.T) {
	// Synthetic key bytes 0..31; the signature covers sorted, compact JSON, not the wire order.
	const key = "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f"
	const id = "0123456789abcdef0123456789abcdef"
	const signature = "a2a5dcd0a216b95235c091e5472625c89c6f189468b44dea71d2686fc20c0187"
	const payload = `{"challenge":{"version":1,"provider":"builtin","purpose":"login",
		"id":"` + id + `","expires_at":4102444800,
		"parameters":{"algorithm":"SHA-256","max_number":127,"salt":"fedcba9876543210fedcba9876543210",
		"targets":["35d6d5f023b11c8b6529d70f119dd6d4495d738b415bbaff7052aa4c5b8bacef",
		"753137d35a34d94e788e4eef5e51bac7198e47c5af7c8b865c68316485056f1b",
		"0eb55da01c30192b83cbe67f73a48154b0b59d054a198ac44e4558a816158478",
		"e4fe0f19f263dfb28922db41d0c26d1450fcd1d89d97e9c8c5b6c6b792515af0"]},
		"signature":"` + signature + `"},"solution":[0,1,63,127]}`
	s, e := storage.Open(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	if e = s.Save(map[string]string{"login_captcha_hmac_key": key}); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Exec(`INSERT INTO login_pow_challenges(challenge_id,provider,fingerprint,expires,ip,username)
		VALUES(?,'builtin',?,4102444800,'ip','demo')`, id, signature); e != nil {
		t.Fatal(e)
	}
	g, e := New(s)
	if e != nil {
		t.Fatal(e)
	}
	for _, tc := range []struct{ raw, want string }{
		{strings.Replace(payload, `"max_number":127`, `"max_number":128`, 1), "signature_mismatch"},
		{strings.Replace(payload, `[0,1,63,127]`, `[0,1,63,126]`, 1), "insufficient_work"},
		{payload, "ok"},
		{payload, "challenge_reused"},
	} {
		if got := g.Verify(base64.StdEncoding.EncodeToString([]byte(tc.raw)), "ip", "demo"); got != tc.want {
			t.Fatalf("legacy proof: got %q, want %q", got, tc.want)
		}
	}
}

// TestGuard persists per-IP failures and keeps other accounts' failures on success.
func TestGuard(t *testing.T) {
	s, e := storage.Open(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	g, e := New(s)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = g.Reserve("ip", "user"); e != nil {
		t.Fatal(e)
	}
	if !g.Status("ip", "").Required || !g.Status("other", "User").Required {
		t.Fatal("threshold")
	}
	if _, e = g.Reserve("ip", "admin"); e != nil {
		t.Fatal(e)
	}
	if e = g.Success("ip", "admin"); e != nil {
		t.Fatal(e)
	}
	g, e = New(s)
	if e != nil || g.Status("ip", "admin").Failures != 1 {
		t.Fatal("lost failures", e)
	}
	for range 2 {
		if _, e = g.Reserve("ip", "user"); e != nil {
			t.Fatal(e)
		}
	}
	if g.Status("ip", "user").Retry == 0 || g.Status("other", "user").Retry != 0 {
		t.Fatal("lockout")
	}
	if e = g.Save(map[string]any{"enabled": false}); e != nil || g.Status("ip", "user").Required {
		t.Fatal(e)
	}
}
