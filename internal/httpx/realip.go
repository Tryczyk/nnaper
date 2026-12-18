package httpx

import (
	"net"
	"net/http"
	"strings"
)

// ParseTrustedProxies parses CIDR ranges or single IP addresses into IPNet values.
func ParseTrustedProxies(entries []string) []*net.IPNet {
	nets := make([]*net.IPNet, 0, len(entries))
	for _, raw := range entries {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		if _, cidr, err := net.ParseCIDR(s); err == nil {
			nets = append(nets, cidr)
			continue
		}
		if ip := net.ParseIP(s); ip != nil {
			bits := 32
			if ip4 := ip.To4(); ip4 != nil {
				ip = ip4
			} else {
				bits = 128
			}
			nets = append(nets, &net.IPNet{IP: ip, Mask: net.CIDRMask(bits, bits)})
		}
	}
	return nets
}

func isIPInNets(ip net.IP, nets []*net.IPNet) bool {
	if ip == nil {
		return false
	}
	for _, n := range nets {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

func parseRemoteHostIP(remoteAddr string) net.IP {
	s := strings.TrimSpace(remoteAddr)
	if s == "" {
		return nil
	}
	if host, _, err := net.SplitHostPort(s); err == nil {
		s = host
	}
	s = strings.Trim(s, "[]")
	return net.ParseIP(s)
}

func extractTrustedForwardedClientIP(r *http.Request, trustedNets []*net.IPNet) string {
	if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
		parts := strings.Split(xff, ",")
		for i := len(parts) - 1; i >= 0; i-- {
			cand := strings.Trim(strings.TrimSpace(parts[i]), "[]")
			ip := net.ParseIP(cand)
			if ip == nil {
				continue
			}
			if !isIPInNets(ip, trustedNets) {
				return ip.String()
			}
		}
		for _, part := range parts {
			if ip := net.ParseIP(strings.Trim(strings.TrimSpace(part), "[]")); ip != nil {
				return ip.String()
			}
		}
	}
	if xri := strings.Trim(strings.TrimSpace(r.Header.Get("X-Real-IP")), "[]"); xri != "" {
		if ip := net.ParseIP(xri); ip != nil {
			return ip.String()
		}
	}
	return ""
}

// TrustedRealIP honors X-Forwarded-For / X-Real-IP strictly when the immediate peer
// belongs to trustedCIDRs, preventing clients from spoofing IPs against rate limiters.
func TrustedRealIP(trustedCIDRs []string) func(http.Handler) http.Handler {
	trustedNets := ParseTrustedProxies(trustedCIDRs)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			peerIP := parseRemoteHostIP(r.RemoteAddr)
			if len(trustedNets) > 0 && isIPInNets(peerIP, trustedNets) {
				if clientIP := extractTrustedForwardedClientIP(r, trustedNets); clientIP != "" {
					r.RemoteAddr = clientIP
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}
