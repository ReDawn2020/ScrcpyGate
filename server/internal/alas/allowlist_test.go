package alas

import (
	"net/netip"
	"slices"
	"strings"
	"testing"
)

func TestAllowedTargetsDefaults(t *testing.T) {
	t.Setenv("ALAS_ALLOWED_HOSTS", "")
	t.Setenv("ALAS_ALLOWED_CIDRS", " \t")
	hosts, cidrs := AllowedTargets()
	if hosts == nil || len(hosts) != 0 || !slices.Equal(cidrs, strings.Split(allowedNetworks, ",")) {
		t.Fatalf("unexpected default policy: hosts=%v cidrs=%v", hosts, cidrs)
	}
}

func TestAllowedTargetsOverrides(t *testing.T) {
	t.Setenv("ALAS_ALLOWED_HOSTS", " Exact.Example., *.Sub.Example, [2001:db8::1], 192.0.2.42, local-host ")
	t.Setenv("ALAS_ALLOWED_CIDRS", " 192.0.2.17/24, ,2001:db8::/32 ")
	hosts, cidrs := AllowedTargets()
	if !slices.Equal(hosts, []string{"exact.example", "*.sub.example", "2001:db8::1", "192.0.2.42", "local-host"}) ||
		!slices.Equal(cidrs, []string{"192.0.2.0/24", "2001:db8::/32"}) {
		t.Fatalf("unexpected override policy: hosts=%v cidrs=%v", hosts, cidrs)
	}
	outside := []netip.Addr{netip.MustParseAddr("10.0.0.1")}
	if !allowed("EXACT.example.", outside) || !allowed("a.b.sub.example", outside) ||
		allowed("child.exact.example", outside) || allowed("sub.example", outside) || allowed("other", outside) {
		t.Fatal("host overrides must distinguish exact matches from wildcard subdomains")
	}
	inside := []netip.Addr{netip.MustParseAddr("192.0.2.8"), netip.MustParseAddr("2001:db8::9")}
	if !allowed("other", inside) || allowed("other", append(inside, outside...)) || allowed("exact.example", nil) {
		t.Fatal("non-overridden targets must resolve entirely inside the replacement ranges")
	}
}

func TestAllowedTargetsMalformed(t *testing.T) {
	t.Setenv("ALAS_ALLOWED_HOSTS", strings.Join([]string{
		"safe.test", "https://user:password@host.test", "user@host.test", "host.test:80",
		"host.test/path", `host.test\secret`, "host.test?token=secret", "host.test#secret",
		"fe80::1%secret", "a b", "a..b", "a-.test", "*.bad.*", "*", "*.", "*bad.test",
		"999.0.0.1", strings.Repeat("x", 64) + ".test",
	}, ","))
	t.Setenv("ALAS_ALLOWED_CIDRS", "10.0.0.0/8,secret=bad,192.168.0.0/16")
	hosts, cidrs := AllowedTargets()
	if !slices.Equal(hosts, []string{"safe.test"}) || cidrs == nil || len(cidrs) != 0 {
		t.Fatalf("malformed policy leaked or failed open: hosts=%v cidrs=%v", hosts, cidrs)
	}
	ips := []netip.Addr{netip.MustParseAddr("10.0.0.1")}
	if allowed("other", ips) || !allowed("safe.test", ips) {
		t.Fatal("a malformed CIDR disables every prefix, not the independent host overrides")
	}
}
