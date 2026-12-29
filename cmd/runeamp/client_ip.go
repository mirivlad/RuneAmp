package main

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
)

func parseTrustedProxies(raw string) ([]*net.IPNet, error) {
	var out []*net.IPNet
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if strings.Contains(part, "/") {
			_, ipnet, e := net.ParseCIDR(part)
			if e != nil {
				return nil, fmt.Errorf("invalid proxy %q: %w", part, e)
			}
			out = append(out, ipnet)
			continue
		}
		ip := net.ParseIP(part)
		if ip == nil {
			return nil, fmt.Errorf("invalid proxy %q", part)
		}
		if v4 := ip.To4(); v4 != nil {
			out = append(out, &net.IPNet{IP: v4, Mask: net.CIDRMask(32, 32)})
		} else {
			out = append(out, &net.IPNet{IP: ip, Mask: net.CIDRMask(128, 128)})
		}
	}
	return out, nil
}

func parseDefaultGateway(r io.Reader) (net.IP, error) {
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 4 || fields[1] != "00000000" || len(fields[2]) != 8 {
			continue
		}
		v, e := strconv.ParseUint(fields[2], 16, 32)
		if e != nil {
			continue
		}
		// /proc/net/route stores IPv4 addresses in little-endian host order.
		return net.IPv4(byte(v), byte(v>>8), byte(v>>16), byte(v>>24)), nil
	}
	if e := scanner.Err(); e != nil {
		return nil, e
	}
	return nil, fmt.Errorf("default gateway not found")
}

func defaultGatewayIP() net.IP {
	f, e := os.Open("/proc/net/route")
	if e != nil {
		return nil
	}
	defer f.Close()
	gw, e := parseDefaultGateway(f)
	if e != nil {
		return nil
	}
	return gw
}

func loadTrustedProxies() ([]*net.IPNet, error) {
	trusted := []*net.IPNet{
		{IP: net.IPv4(127, 0, 0, 0), Mask: net.CIDRMask(8, 32)},
		{IP: net.IPv6loopback, Mask: net.CIDRMask(128, 128)},
	}
	if raw := strings.TrimSpace(os.Getenv("RUNEAMP_TRUSTED_PROXIES")); raw != "" {
		extra, e := parseTrustedProxies(raw)
		if e != nil {
			return nil, fmt.Errorf("RUNEAMP_TRUSTED_PROXIES: %w", e)
		}
		return append(trusted, extra...), nil
	}
	if gw := defaultGatewayIP(); gw != nil {
		if v4 := gw.To4(); v4 != nil {
			trusted = append(trusted, &net.IPNet{IP: v4, Mask: net.CIDRMask(32, 32)})
		} else {
			trusted = append(trusted, &net.IPNet{IP: gw, Mask: net.CIDRMask(128, 128)})
		}
	}
	return trusted, nil
}

func parseClientIP(s string) net.IP {
	s = strings.TrimSpace(s)
	if ip := net.ParseIP(s); ip != nil {
		return ip
	}
	if host, _, e := net.SplitHostPort(s); e == nil {
		return net.ParseIP(host)
	}
	return nil
}

func trustedIP(ip net.IP, trusted []*net.IPNet) bool {
	if v4 := ip.To4(); v4 != nil {
		ip = v4
	}
	for _, network := range trusted {
		if network.Contains(ip) {
			return true
		}
	}
	return false
}

// clientAddress returns the client IP for rate limiting. Forwarding headers are
// only used when the direct peer is a configured or local reverse proxy; any
// left-hand entries in X-Forwarded-For remain untrusted, so the rightmost
// untrusted address is selected.
func clientAddress(r *http.Request, trusted []*net.IPNet) string {
	host, _, e := net.SplitHostPort(r.RemoteAddr)
	if e != nil {
		host = r.RemoteAddr
	}
	remote := net.ParseIP(host)
	canonical := host
	if remote != nil {
		canonical = remote.String()
	}
	if remote == nil || !trustedIP(remote, trusted) {
		return canonical
	}
	if values := r.Header.Values("X-Forwarded-For"); len(values) > 0 {
		parts := strings.Split(strings.Join(values, ","), ",")
		fallback := ""
		for i := len(parts) - 1; i >= 0; i-- {
			ip := parseClientIP(parts[i])
			if ip == nil {
				continue
			}
			if trustedIP(ip, trusted) {
				if fallback == "" {
					fallback = ip.String()
				}
				continue
			}
			return ip.String()
		}
		if fallback != "" {
			return fallback
		}
	}
	if ip := parseClientIP(r.Header.Get("X-Real-IP")); ip != nil {
		return ip.String()
	}
	return canonical
}

func (a *Accounts) clientAddress(r *http.Request) string {
	return clientAddress(r, a.trustedProxies)
}
