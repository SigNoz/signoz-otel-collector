package spanurl

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParse(t *testing.T) {
	testCases := []struct {
		name         string
		raw          string
		wantHost     string
		wantHostname string
	}{
		{name: "HTTPS", raw: "https://orders.example/cart", wantHost: "orders.example", wantHostname: "orders.example"},
		{name: "UpperCaseScheme", raw: "HTTPS://billing.example/x", wantHost: "billing.example", wantHostname: "billing.example"},
		{name: "WebSocketScheme", raw: "wss://stream.example:9443/feed", wantHost: "stream.example:9443", wantHostname: "stream.example"},
		{name: "GRPCScheme", raw: "grpc://ledger.example:50051", wantHost: "ledger.example:50051", wantHostname: "ledger.example"},
		{name: "SchemeWithPlus", raw: "git+ssh://code.example/repo", wantHost: "code.example", wantHostname: "code.example"},
		{name: "NoScheme_DigitFirst", raw: "10.0.0.5://x", wantHost: "10.0.0.5:", wantHostname: "10.0.0.5"},
		{name: "NoScheme_HostAndPath", raw: "search.example/find", wantHost: "search.example", wantHostname: "search.example"},
		{name: "NoScheme_HostPortAndPath", raw: "cache.example:8443/get", wantHost: "cache.example:8443", wantHostname: "cache.example"},
		{name: "NoScheme_HostAndPort", raw: "localhost:8080", wantHost: "localhost:8080", wantHostname: "localhost"},
		{name: "NoScheme_SchemeSeparatorInQuery", raw: "auth.example/login?next=https://shop.example/", wantHost: "auth.example", wantHostname: "auth.example"},
		{name: "IPv6WithPort", raw: "https://[2001:db8::1]:443/x", wantHost: "[2001:db8::1]:443", wantHostname: "2001:db8::1"},
		{name: "PortWithNoHost", raw: "https://:443/x", wantHost: ":443", wantHostname: ""},
		{name: "PathOnly", raw: "/checkout", wantHost: "", wantHostname: ""},
		{name: "Empty", raw: "", wantHost: "", wantHostname: ""},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			parsed, err := Parse(testCase.raw)
			require.NoError(t, err)
			assert.Equal(t, testCase.wantHost, parsed.Host)
			assert.Equal(t, testCase.wantHostname, parsed.Hostname())
		})
	}
}

func TestParseError(t *testing.T) {
	testCases := []struct {
		name string
		raw  string
	}{
		{name: "OpenBracket", raw: "http://[::1"},
		{name: "NoScheme_SpaceInHost", raw: "not a url"},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			_, err := Parse(testCase.raw)
			assert.Error(t, err)
		})
	}
}
