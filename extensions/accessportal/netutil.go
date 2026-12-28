package accessportal

import (
	"fmt"
	"net/http"
	"net/netip"
	"strings"
)

// TrustedProxyMatcher matches IP addresses against a configured list of trusted proxy IPs/CIDRs.
type TrustedProxyMatcher struct {
	prefixes []netip.Prefix
}

// NewTrustedProxyMatcher parses IP addresses and CIDRs into a TrustedProxyMatcher.
func NewTrustedProxyMatcher(entries []string) (*TrustedProxyMatcher, error) {
	if len(entries) == 0 {
		return &TrustedProxyMatcher{}, nil
	}
	prefixes := make([]netip.Prefix, 0, len(entries))
	for _, entry := range entries {
		prefix, errParse := parseAddrOrPrefix(entry)
		if errParse != nil {
			return nil, fmt.Errorf("%w: invalid trusted proxy %q: %v", ErrInvalidInput, entry, errParse)
		}
		prefixes = append(prefixes, prefix)
	}
	return &TrustedProxyMatcher{prefixes: prefixes}, nil
}

// Contains reports whether addr falls within any configured trusted proxy prefix.
func (m *TrustedProxyMatcher) Contains(addr netip.Addr) bool {
	if m == nil || !addr.IsValid() || len(m.prefixes) == 0 {
		return false
	}
	normalized := addr.Unmap()
	for _, prefix := range m.prefixes {
		if prefix.Contains(normalized) {
			return true
		}
	}
	return false
}

// ResolveClientIP determines the real client IP using right-to-left X-Forwarded-For traversal
// only when the immediate peer (r.RemoteAddr) is a trusted proxy.
func ResolveClientIP(r *http.Request, trusted *TrustedProxyMatcher) netip.Addr {
	if r == nil {
		return netip.Addr{}
	}
	remoteAddr := parseRemoteAddr(r.RemoteAddr)
	if !remoteAddr.IsValid() {
		return netip.Addr{}
	}
	if trusted == nil || !trusted.Contains(remoteAddr) {
		return remoteAddr
	}

	if xffValues := r.Header.Values("X-Forwarded-For"); len(xffValues) > 0 {
		xff := strings.Join(xffValues, ",")
		parts := strings.Split(xff, ",")
		var leftmostValid netip.Addr
		for i := len(parts) - 1; i >= 0; i-- {
			candidate := parseAddr(parts[i])
			if !candidate.IsValid() {
				continue
			}
			leftmostValid = candidate
			if !trusted.Contains(candidate) {
				return candidate
			}
		}
		if leftmostValid.IsValid() {
			return leftmostValid
		}
	}

	if xRealIP := parseAddr(r.Header.Get("X-Real-IP")); xRealIP.IsValid() {
		return xRealIP
	}
	return remoteAddr
}

// IsRequestHTTPS reports whether the request arrived over HTTPS, honoring forwarded proto headers
// only when r.RemoteAddr belongs to a trusted proxy.
func IsRequestHTTPS(r *http.Request, trusted *TrustedProxyMatcher) bool {
	if r == nil {
		return false
	}
	// The server's connection wrapper gives plain HTTP requests a non-nil, zero-value TLS state.
	if r.TLS != nil && r.TLS.HandshakeComplete {
		return true
	}
	remoteAddr := parseRemoteAddr(r.RemoteAddr)
	if trusted == nil || !remoteAddr.IsValid() || !trusted.Contains(remoteAddr) {
		return false
	}
	if xfpValues := r.Header.Values("X-Forwarded-Proto"); len(xfpValues) > 0 {
		joined := strings.Join(xfpValues, ",")
		parts := strings.Split(joined, ",")
		for i := len(parts) - 1; i >= 0; i-- {
			val := strings.TrimSpace(parts[i])
			if val != "" {
				return strings.EqualFold(val, "https")
			}
		}
	}
	if fwd := r.Header.Get("Forwarded"); fwd != "" {
		for _, segment := range strings.Split(fwd, ";") {
			kv := strings.SplitN(strings.TrimSpace(segment), "=", 2)
			if len(kv) == 2 && strings.EqualFold(strings.TrimSpace(kv[0]), "proto") {
				val := strings.Trim(strings.TrimSpace(kv[1]), `"`)
				return strings.EqualFold(val, "https")
			}
		}
	}
	return false
}

// ValidateIPAllowlist validates and canonicalizes a slice of IP addresses or CIDRs.
func ValidateIPAllowlist(entries []string) ([]string, error) {
	if len(entries) == 0 {
		return nil, nil
	}
	out := make([]string, 0, len(entries))
	seen := make(map[string]struct{}, len(entries))
	for _, entry := range entries {
		trimmed := strings.TrimSpace(entry)
		if trimmed == "" {
			continue
		}
		prefix, errParse := parseAddrOrPrefix(trimmed)
		if errParse != nil {
			return nil, fmt.Errorf("%w: invalid IP/CIDR %q: %v", ErrInvalidInput, trimmed, errParse)
		}
		canonical := prefix.String()
		if _, ok := seen[canonical]; ok {
			continue
		}
		seen[canonical] = struct{}{}
		out = append(out, canonical)
	}
	return out, nil
}

// MatchIPAllowlist reports whether addr is allowed by entries. An empty allowlist allows all IPs.
func MatchIPAllowlist(addr netip.Addr, entries []string) bool {
	if len(entries) == 0 {
		return true
	}
	if !addr.IsValid() {
		return false
	}
	normalized := addr.Unmap()
	for _, entry := range entries {
		prefix, errParse := parseAddrOrPrefix(entry)
		if errParse != nil {
			continue
		}
		if prefix.Contains(normalized) {
			return true
		}
	}
	return false
}

func parseRemoteAddr(remote string) netip.Addr {
	trimmed := strings.TrimSpace(remote)
	if trimmed == "" {
		return netip.Addr{}
	}
	if addrPort, errPort := netip.ParseAddrPort(trimmed); errPort == nil {
		return addrPort.Addr().Unmap()
	}
	return parseAddr(trimmed)
}

func parseAddr(raw string) netip.Addr {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return netip.Addr{}
	}
	addr, errAddr := netip.ParseAddr(trimmed)
	if errAddr != nil {
		return netip.Addr{}
	}
	return addr.Unmap()
}

func parseAddrOrPrefix(raw string) (netip.Prefix, error) {
	trimmed := strings.TrimSpace(raw)
	if strings.Contains(trimmed, "/") {
		prefix, errPrefix := netip.ParsePrefix(trimmed)
		if errPrefix != nil {
			return netip.Prefix{}, errPrefix
		}
		addr := prefix.Addr().Unmap()
		bits := prefix.Bits()
		if prefix.Addr().Is4In6() && bits >= 96 {
			bits -= 96
		}
		return netip.PrefixFrom(addr, bits).Masked(), nil
	}
	addr, errAddr := netip.ParseAddr(trimmed)
	if errAddr != nil {
		return netip.Prefix{}, errAddr
	}
	addr = addr.Unmap()
	return netip.PrefixFrom(addr, addr.BitLen()), nil
}
