package router

import (
	"context"
	"testing"

	"github.com/open-telemetry/opentelemetry-collector-contrib/pkg/stanza/entry"
	"github.com/open-telemetry/opentelemetry-collector-contrib/pkg/stanza/operator"
	"github.com/open-telemetry/opentelemetry-collector-contrib/pkg/stanza/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/confmap"
)

func TestTransformer_Filter(t *testing.T) {
	testCases := []struct {
		name     string
		route    map[string]any
		body     any
		expected string
		errMsg   string
	}{
		{name: "FilterMatches", route: map[string]any{"filter": `body.user.name = 'ada'`, "output": "matched"}, body: `{"user": {"name": "ada"}}`, expected: "matched"},
		{name: "FilterDoesNotMatch", route: map[string]any{"filter": `body CONTAINS 'timeout'`, "output": "matched"}, body: "ok", expected: "fallback"},
		{name: "ExprStillWorks", route: map[string]any{"expr": `body == "ok"`, "output": "matched"}, body: "ok", expected: "matched"},
		{name: "ExprAndFilter", route: map[string]any{"expr": "true", "filter": `body = 'ok'`, "output": "matched"}, errMsg: "route cannot have both expr and filter"},
		{name: "InvalidFilter", route: map[string]any{"filter": `body =`, "output": "matched"}, errMsg: "failed to compile filter 'body ='"},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			config := NewConfig()
			require.NoError(t, confmap.NewFromStringMap(map[string]any{"routes": []any{testCase.route}, "default": "fallback"}).Unmarshal(config, confmap.WithIgnoreUnused()))

			built, err := config.Build(componenttest.NewNopTelemetrySettings())
			if testCase.errMsg != "" {
				require.ErrorContains(t, err, testCase.errMsg)
				return
			}
			require.NoError(t, err)

			received := []string{}
			outputs := []operator.Operator{}
			for _, id := range []string{"matched", "fallback"} {
				output := testutil.NewMockOperator(id)
				output.On("Process", mock.Anything, mock.Anything).Run(func(mock.Arguments) { received = append(received, id) }).Return(nil)
				outputs = append(outputs, output)
			}

			router := built.(*Transformer)
			require.NoError(t, router.SetOutputs(outputs))
			require.NoError(t, router.Process(context.Background(), &entry.Entry{Body: testCase.body}))
			assert.Equal(t, []string{testCase.expected}, received)
		})
	}
}
