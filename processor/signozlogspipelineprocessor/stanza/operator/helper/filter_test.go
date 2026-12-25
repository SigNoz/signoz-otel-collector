package signozstanzahelper

import (
	"testing"

	"github.com/open-telemetry/opentelemetry-collector-contrib/pkg/stanza/entry"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCompileFilter(t *testing.T) {
	record := &entry.Entry{
		Body:         `{"user": {"id": 42, "name": "Ada"}, "msg": "Request Timeout"}`,
		Attributes:   map[string]any{"code": "200", "size": int64(9007199254740993), "ratio": 0.5, "ok": true, "http.method": "GET", "tags": []any{"a"}},
		Resource:     map[string]any{"service.name": "nginx", "k8s.pod.label.app-kubernetes-io/name": "web"},
		Severity:     entry.Error,
		SeverityText: "ERROR",
	}

	testCases := []struct {
		filter   string
		expected bool
	}{
		{filter: `resource.service.name = 'nginx'`, expected: true},
		{filter: `resource.k8s.pod.label.app-kubernetes-io/name = 'web'`, expected: true},
		{filter: `attribute.http.method IN ['GET', 'HEAD']`, expected: true},
		{filter: `attribute.http.method NOT IN ['GET']`, expected: false},
		{filter: `attribute.code = 200`, expected: true},
		{filter: `attribute.code >= 200 AND attribute.code < 300`, expected: true},
		{filter: `attribute.size = 9007199254740993`, expected: true},
		{filter: `attribute.size = '9007199254740993'`, expected: true},
		{filter: `attribute.size = 9007199254740992`, expected: false},
		{filter: `attribute.ratio > -1.5`, expected: true},
		{filter: `attribute.ok = true AND attribute.ok = 'true'`, expected: true},
		{filter: `attribute.http.method > 1`, expected: false},
		{filter: `attribute.http.method contains 'ge'`, expected: true},
		{filter: `attribute.http.method REGEXP '^get$'`, expected: false},
		{filter: `body CONTAINS 'timeout'`, expected: true},
		{filter: `body REGEXP 'request timeout'`, expected: true},
		{filter: `body.msg REGEXP 'request'`, expected: false},
		{filter: `body.user.id = 42 AND body.user.name CONTAINS 'ada'`, expected: true},
		{filter: `body.user.id.deeper = 1`, expected: false},
		{filter: `body.user EXISTS`, expected: true},
		{filter: `severity_text = 'ERROR' AND severity_number >= 17`, expected: true},
		{filter: `attribute.absent = 'x'`, expected: false},
		{filter: `attribute.absent != 'x'`, expected: true},
		{filter: `attribute.absent < 1`, expected: false},
		{filter: `attribute.absent CONTAINS 'x'`, expected: false},
		{filter: `attribute.absent NOT CONTAINS 'x'`, expected: true},
		{filter: `attribute.absent NOT REGEXP 'x'`, expected: true},
		{filter: `attribute.absent NOT IN ['x']`, expected: true},
		{filter: `attribute.absent EXISTS`, expected: false},
		{filter: `attribute.absent NOT EXISTS`, expected: true},
		{filter: `NOT (attribute.ok = true OR attribute.absent EXISTS)`, expected: false},
	}

	for _, testCase := range testCases {
		t.Run(testCase.filter, func(t *testing.T) {
			program, hasBodyFieldRef, err := CompileFilter(testCase.filter)
			require.NoError(t, err)

			require.NoError(t, RunWithExprEnv(record, hasBodyFieldRef, nil, func(env map[string]any) error {
				actual, err := program.Bool(env)
				assert.Equal(t, testCase.expected, actual)
				return err
			}))
		})
	}
}

func TestCompileFilter_Invalid(t *testing.T) {
	testCases := []struct {
		name   string
		filter string
	}{
		{name: "Syntax", filter: `attribute.a =`},
		{name: "InvalidRegexp", filter: `attribute.a REGEXP '('`},
		{name: "RegexpFromField", filter: `attribute.a REGEXP attribute.b`},
		{name: "NotBool", filter: `'a'`},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			_, _, err := CompileFilter(testCase.filter)
			assert.Error(t, err)
		})
	}
}
