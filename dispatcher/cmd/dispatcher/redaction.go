package main

import (
	"fmt"
	"net/url"
	"regexp"
)

var (
	privateIPPattern = regexp.MustCompile(`\b(?:127\.\d{1,3}\.\d{1,3}\.\d{1,3}|10\.\d{1,3}\.\d{1,3}\.\d{1,3}|172\.(?:1[6-9]|2\d|3[01])\.\d{1,3}\.\d{1,3}|192\.168\.\d{1,3}\.\d{1,3}|localhost)\b`)
	urlPattern       = regexp.MustCompile(`https?://[^\s,)"']+`)
	bearerPattern    = regexp.MustCompile(`Bearer\s+[A-Za-z0-9\-._~+/]+=*\b`)
)

// stripInternalDetails removes internal URLs, IPs, and tokens from error messages.
func stripInternalDetails(err error) error {
	if err == nil {
		return nil
	}

	str := err.Error()

	str = privateIPPattern.ReplaceAllString(str, "[redacted-host]")

	str = urlPattern.ReplaceAllStringFunc(str, func(u string) string {
		if parsed, err := url.Parse(u); err == nil && parsed.Hostname() != "" {
			return "[redacted-url:" + parsed.Hostname() + "]"
		}
		return "[redacted-url]"
	})

	str = bearerPattern.ReplaceAllString(str, "Bearer [redacted-token]")

	if str != err.Error() {
		return fmt.Errorf("%s", str)
	}
	return err
}
