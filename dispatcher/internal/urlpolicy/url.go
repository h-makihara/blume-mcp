// Package urlpolicy validates internal endpoints against explicit host suffixes.
package urlpolicy

import (
	"net/url"
	"strings"
)

// isAllowedHost checks if a host is allowed by the allowlist.
// It normalizes leading/trailing dots in the allowlist entries.
// If allowList is empty, it rejects all hosts (fail-close).
func isAllowedHost(host string, allowList []string) bool {
	for _, allowed := range allowList {
		normalized := strings.Trim(strings.TrimSpace(allowed), ".")
		if normalized == "" {
			continue
		}
		if host == normalized || strings.HasSuffix(host, "."+normalized) {
			return true
		}
	}
	return false
}

// ValidEndpoint accepts HTTP URLs with the expected path and an allowed host.
// Credentials, explicit ports, query parameters, and fragments are rejected.
func ValidEndpoint(raw, path string, allowList []string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" || u.User != nil || u.Port() != "" || strings.HasSuffix(u.Host, ":") || u.Hostname() == "" {
		return false
	}
	if u.Path != path || u.RawQuery != "" || u.ForceQuery || strings.Contains(raw, "#") || u.Fragment != "" {
		return false
	}

	return isAllowedHost(u.Hostname(), allowList)
}

// DefaultAllowedSuffix returns the default Kubernetes cluster suffix for the given environment.
func DefaultAllowedSuffix(environment string) string {
	if environment == "" {
		return ""
	}
	return "blume-mcp-" + environment + ".svc.cluster.local"
}
