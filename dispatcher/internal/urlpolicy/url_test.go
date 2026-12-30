package urlpolicy

import "testing"

func TestValidEndpoint(t *testing.T) {
	tests := []struct {
		name string
		url  string
		want bool
	}{
		{name: "allowed host", url: "http://example.com/llms.txt", want: true},
		{name: "allowed subdomain", url: "http://svc.example.com/llms.txt", want: true},
		{name: "suffix boundary", url: "http://notexample.com/llms.txt"},
		{name: "untrusted suffix", url: "http://example.com.evil.com/llms.txt"},
		{name: "wrong scheme", url: "https://example.com/llms.txt"},
		{name: "credentials", url: "http://user:pass@example.com/llms.txt"},
		{name: "explicit port", url: "http://example.com:80/llms.txt"},
		{name: "wrong path", url: "http://example.com/mcp"},
		{name: "query", url: "http://example.com/llms.txt?key=value"},
		{name: "fragment", url: "http://example.com/llms.txt#section"},
		{name: "missing host", url: "http:///llms.txt"},
		{name: "malformed", url: "://example.com/llms.txt"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ValidEndpoint(tt.url, "/llms.txt", []string{" .example.com. "}); got != tt.want {
				t.Errorf("ValidEndpoint(%q) = %t, want %t", tt.url, got, tt.want)
			}
		})
	}
	for _, allowList := range [][]string{nil, {"", " . "}} {
		if ValidEndpoint("http://example.com/llms.txt", "/llms.txt", allowList) {
			t.Errorf("empty allowlist %q accepted an endpoint", allowList)
		}
	}
}

func TestValidEndpointDotBoundary(t *testing.T) {
	allowList := []string{"example.com"}

	tests := []struct {
		url     string
		allowed bool
	}{
		{"http://svc.example.com/path", true},
		{"http://example.com/path", true},
		{"http://notexample.com/path", false},
		{"http://example.com.evil.com/path", false},
		{"https://example.com/path", false},
		{"http://example.com:8080/path", false},
	}

	for _, tt := range tests {
		got := ValidEndpoint(tt.url, "/path", allowList)
		if got != tt.allowed {
			t.Errorf("ValidEndpoint(%q) = %v, want %v", tt.url, got, tt.allowed)
		}
	}
}

func TestValidEndpointEmptyAllowlist(t *testing.T) {
	// Empty allowlist should reject all URLs (fail-close)
	tests := []struct {
		url     string
		allowed bool
	}{
		{"http://any-host.com/path", false},
		{"http://another-host.com/path", false},
	}

	for _, tt := range tests {
		got := ValidEndpoint(tt.url, "/path", nil)
		if got != tt.allowed {
			t.Errorf("ValidEndpoint([], %q) = %v, want %v", tt.url, got, tt.allowed)
		}
	}
}

func TestValidEndpointLeadingDotNormalization(t *testing.T) {
	// Leading dot in suffix should be normalized correctly
	allowList := []string{".example.com"}

	tests := []struct {
		url     string
		allowed bool
	}{
		{"http://svc.example.com/path", true},
		{"http://example.com/path", true},
		{"http://notexample.com/path", false},
	}

	for _, tt := range tests {
		got := ValidEndpoint(tt.url, "/path", allowList)
		if got != tt.allowed {
			t.Errorf("ValidEndpoint([.example.com], %q) = %v, want %v", tt.url, got, tt.allowed)
		}
	}
}

func TestEmptyURLDelimitersRejected(t *testing.T) {
	for _, url := range []string{"http://example.com:/llms.txt", "http://example.com/llms.txt?", "http://example.com/llms.txt#"} {
		if ValidEndpoint(url, "/llms.txt", []string{"example.com"}) {
			t.Fatalf("accepted %q", url)
		}
	}
}
