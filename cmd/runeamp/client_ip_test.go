package main

import (
	"net"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestParseDefaultGateway(t *testing.T) {
	sample := "Iface\tDestination\tGateway\tFlags\tRefCnt\tUse\tMetric\tMask\tMTU\tWindow\tIRTT\n" +
		"eth0\t00000000\t01B0A8C0\t0003\t0\t0\t0\t00000000\t0\t0\t0\n" +
		"eth0\t00B0A8C0\t00000000\t0001\t0\t0\t0\t00F0FFFF\t0\t0\t0\n"
	gw, e := parseDefaultGateway(strings.NewReader(sample))
	if e != nil || !gw.Equal(net.IPv4(192, 168, 176, 1)) {
		t.Fatalf("gateway: %v %v", gw, e)
	}
}

func TestClientAddressTrustedProxy(t *testing.T) {
	trusted, e := parseTrustedProxies("127.0.0.1/32,10.0.0.0/8,::1/128")
	if e != nil {
		t.Fatal(e)
	}
	cases := []struct {
		name, remote, xff, real, want string
	}{
		{"trusted xff", "127.0.0.1:1234", "203.0.113.5", "", "203.0.113.5"},
		{"trusted rightmost untrusted", "127.0.0.1:1234", "198.51.100.1, 203.0.113.6", "", "203.0.113.6"},
		{"trusted real ip fallback", "127.0.0.1:1234", "", "203.0.113.7", "203.0.113.7"},
		{"invalid xff falls back to real", "127.0.0.1:1234", "not-an-ip", "203.0.113.8", "203.0.113.8"},
		{"untrusted source ignores headers", "192.0.2.10:1234", "203.0.113.9", "203.0.113.10", "192.0.2.10"},
		{"ipv6 canonical", "[::1]:1234", "2001:0db8::1", "", "2001:db8::1"},
		{"trusted chain skips trusted proxy", "127.0.0.1:1234", "203.0.113.1, 10.1.2.3", "", "203.0.113.1"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := httptest.NewRequest("POST", "/api/login", nil)
			r.RemoteAddr = c.remote
			if c.xff != "" {
				r.Header.Set("X-Forwarded-For", c.xff)
			}
			if c.real != "" {
				r.Header.Set("X-Real-IP", c.real)
			}
			if got := clientAddress(r, trusted); got != c.want {
				t.Fatalf("got %q want %q", got, c.want)
			}
		})
	}
}

func TestDefaultGatewayTrustedWithoutEnv(t *testing.T) {
	gw := defaultGatewayIP()
	if gw == nil {
		t.Skip("default gateway unavailable")
	}
	t.Setenv("RUNEAMP_TRUSTED_PROXIES", "")
	trusted, e := loadTrustedProxies()
	if e != nil {
		t.Fatal(e)
	}
	r := httptest.NewRequest("POST", "/api/login", nil)
	r.RemoteAddr = net.JoinHostPort(gw.String(), "1234")
	r.Header.Set("X-Forwarded-For", "203.0.113.77")
	if got := clientAddress(r, trusted); got != "203.0.113.77" {
		t.Fatalf("default gateway proxy not trusted: got %q", got)
	}
	r.RemoteAddr = "203.0.113.200:1234"
	if got := clientAddress(r, trusted); got != "203.0.113.200" {
		t.Fatalf("untrusted X-Forwarded-For accepted: got %q", got)
	}
}

func TestTrustedProxyConfigValidation(t *testing.T) {
	if _, e := parseTrustedProxies("127.0.0.1, 10.0.0.0/8"); e != nil {
		t.Fatal(e)
	}
	if _, e := parseTrustedProxies("not-an-ip"); e == nil {
		t.Fatal("invalid proxy accepted")
	}
}
