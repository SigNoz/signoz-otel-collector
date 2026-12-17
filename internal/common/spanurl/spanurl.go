// Package spanurl parses the URL attributes of a span. The span-metrics
// processor and the traces exporter must read the host of a URL the same way.
package spanurl

import (
	"net/url"
	"strings"
)

// Parse parses the value of a URL attribute. A value with no scheme, for
// example orders.example:8443/cart, gets http:// in front, because url.Parse
// reads the host of such a value as the scheme.
//
// url pattern from godoc [scheme:][//[userinfo@]host][/]path[?query][#fragment]
func Parse(raw string) (*url.URL, error) {
	if !hasScheme(raw) {
		raw = "http://" + raw
	}
	return url.Parse(raw)
}

// hasScheme reports whether raw starts with a scheme and "://". A "://" later
// in the value, for example in a query, does not count.
func hasScheme(raw string) bool {
	end := strings.Index(raw, "://")
	if end <= 0 {
		return false
	}
	for i := 0; i < end; i++ {
		c := raw[i]
		switch {
		case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z':
		case i > 0 && ('0' <= c && c <= '9' || c == '+' || c == '-' || c == '.'):
		default:
			return false
		}
	}
	return true
}
