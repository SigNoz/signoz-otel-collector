package signozstanzahelper

import (
	"sync"
	"testing"

	"github.com/open-telemetry/opentelemetry-collector-contrib/pkg/stanza/entry"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCompileFilter(t *testing.T) {
	record := &entry.Entry{
		Body:         `{"user": {"id": 42, "name": "Ada"}, "msg": "Request Timeout"}`,
		Attributes:   map[string]any{"code": "200", "ratio": 0.5, "http.method": "GET"},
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
		{filter: `attribute.code IN [200, 204]`, expected: true},
		{filter: `attribute.code >= 200 AND attribute.code < 300`, expected: true},
		{filter: `attribute.ratio > -1.5`, expected: true},
		{filter: `attribute.code IN ['200', 'a']`, expected: true},
		{filter: `severity_number IN ['a']`, expected: false},
		{filter: `body.user.id = '42'`, expected: true},
		{filter: `body.user.id CONTAINS '4'`, expected: true},
		{filter: `attribute.http.method contains 'ge'`, expected: true},
		{filter: `attribute.http.method REGEXP '^GET$'`, expected: true},
		{filter: `body CONTAINS 'timeout'`, expected: true},
		{filter: `body.msg REGEXP 'request'`, expected: false},
		{filter: `body.user.id = 42 AND body.user.name CONTAINS 'ada'`, expected: true},
		{filter: `attribute.absent < 1`, expected: false},
		{filter: `NOT (attribute.absent < 1)`, expected: true},
		{filter: `attribute.absent < 1 OR attribute.code = 200`, expected: true},
		{filter: `attribute.http.method > 1`, expected: false},
		{filter: `body.absent.id = 1`, expected: false},
		{filter: `body.absent.id != 1`, expected: true},
		{filter: `body.absent.id NOT CONTAINS 'x'`, expected: true},
		{filter: `body.absent.id NOT EXISTS`, expected: true},
		{filter: `body.user.id.deeper = 1`, expected: false},
		{filter: `body.user EXISTS`, expected: true},
		{filter: `severity_text = 'ERROR' AND severity_number >= 17`, expected: true},
		{filter: `attribute.absent = 'x'`, expected: false},
		{filter: `attribute.absent != 'x'`, expected: true},
		{filter: `attribute.absent CONTAINS 'x'`, expected: false},
		{filter: `attribute.absent NOT CONTAINS 'x'`, expected: true},
		{filter: `attribute.absent NOT REGEXP 'x'`, expected: true},
		{filter: `attribute.absent NOT IN ['x']`, expected: true},
		{filter: `attribute.absent EXISTS`, expected: false},
		{filter: `attribute.absent NOT EXISTS`, expected: true},
		{filter: `NOT (attribute.code = 200 OR attribute.absent EXISTS)`, expected: false},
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

func TestCompileFilter_UnprefixedField(t *testing.T) {
	structuredBody := map[string]any{"env": "body", "only": map[string]any{"in": map[string]any{"body": 42}}, "tags": []any{"x"}}

	testCases := []struct {
		filter   string
		body     any
		expected bool
	}{
		{filter: `service.name = 'nginx'`, expected: true},
		{filter: `service = 'legacy'`, expected: true},
		{filter: `env = 'resource'`, body: structuredBody, expected: true},
		{filter: `attribute.env = 'attribute'`, body: structuredBody, expected: true},
		{filter: `body.env = 'body'`, body: structuredBody, expected: true},
		{filter: `region = 'attribute'`, body: `{"region": "body"}`, expected: true},
		{filter: `http.status_code >= 200 AND http.status_code IN [200, 204]`, expected: true},
		{filter: `http.method contains 'ge'`, expected: true},
		{filter: `only.in.body = 42`, body: structuredBody, expected: true},
		{filter: `only.in.body = 42`, body: `{"only": {"in": {"body": 42}}}`, expected: true},
		{filter: `only.in.body.deeper EXISTS`, body: structuredBody, expected: false},
		{filter: `tags[0] = 'x'`, body: structuredBody, expected: true},
		{filter: `only.in.body = 42`, body: "plain text", expected: false},
		{filter: `app.kubernetes.io/name = 'web'`, expected: true},
		{filter: `k8s.pod.label.app-kubernetes-io/part-of EXISTS`, expected: true},
		{filter: `NOT (app.kubernetes.io/name NOT IN ['web'])`, expected: true},
		{filter: `severity_text = 'ERROR'`, expected: true},
		{filter: `absent.key EXISTS`, expected: false},
		{filter: `absent.key NOT EXISTS`, expected: true},
		{filter: `absent.key < 1 OR service.name = 'nginx'`, expected: true},
		{filter: `isJSON(body)`, body: `{}`, expected: true},
	}

	for _, testCase := range testCases {
		t.Run(testCase.filter, func(t *testing.T) {
			record := &entry.Entry{
				Body:         testCase.body,
				Resource:     map[string]any{"service.name": "nginx", "service": "legacy", "env": "resource", "app.kubernetes.io/name": "web"},
				Attributes:   map[string]any{"env": "attribute", "region": "attribute", "http.method": "GET", "http.status_code": "200", "severity_text": "attribute", "k8s.pod.label.app-kubernetes-io/part-of": "shop"},
				SeverityText: "ERROR",
			}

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

func TestCompileFilter_StructuredBody_ComparedWithText(t *testing.T) {
	program, hasBodyFieldRef, err := CompileFilter(`body = 'x' OR severity_text = 'ERROR'`)
	require.NoError(t, err)

	record := &entry.Entry{Body: map[string]any{"msg": "x"}, SeverityText: "ERROR"}
	require.NoError(t, RunWithExprEnv(record, hasBodyFieldRef, nil, func(env map[string]any) error {
		actual, err := program.Bool(env)
		assert.True(t, actual)
		return err
	}))
}

func TestCompileFilter_DifferentBodyTypes_Concurrent(t *testing.T) {
	program, hasBodyFieldRef, err := CompileFilter(`body.user.name = 'ada' OR user.name = 'bob' OR body CONTAINS 'TIMEOUT'`)
	require.NoError(t, err)

	testCases := []struct {
		body     any
		expected bool
	}{
		{body: "request timeout", expected: true},
		{body: `{"user": {"name": "ada"}}`, expected: true},
		{body: map[string]any{"user": map[string]any{"name": "ada"}}, expected: true},
		{body: map[string]any{"user": map[string]any{"name": "bob"}}, expected: true},
		{body: map[string]any{"msg": "timeout"}, expected: false},
		{body: nil, expected: false},
	}

	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for _, testCase := range testCases {
				err := RunWithExprEnv(&entry.Entry{Body: testCase.body}, hasBodyFieldRef, nil, func(env map[string]any) error {
					actual, err := program.Bool(env)
					assert.Equal(t, testCase.expected, actual, "%v", testCase.body)
					return err
				})
				assert.NoError(t, err)
			}
		})
	}
	wg.Wait()
}

func TestCompileFilter_Invalid(t *testing.T) {
	testCases := []struct {
		name   string
		filter string
	}{
		{name: "Syntax", filter: `attribute.a =`},
		{name: "NotBool", filter: `'a'`},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			_, _, err := CompileFilter(testCase.filter)
			assert.Error(t, err)
		})
	}
}
