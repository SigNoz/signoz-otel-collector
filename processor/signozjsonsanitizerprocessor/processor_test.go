package signozjsonsanitizerprocessor

import (
	"context"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/ptrace"
)

func TestProcessLogs(t *testing.T) {
	testCases := []struct {
		name          string
		fields        []Field
		expectedBody  any
		expectedAttrs map[string]any
	}{
		{
			name:          "BodyAndAttributes_BothSanitized",
			fields:        []Field{FieldBody, FieldAttributes},
			expectedBody:  map[string]any{"msg": "slow"},
			expectedAttrs: map[string]any{"code": int64(500)},
		},
		{
			name:          "BodyOnly_AttributesUntouched",
			fields:        []Field{FieldBody},
			expectedBody:  map[string]any{"msg": "slow"},
			expectedAttrs: map[string]any{"ratio": math.Inf(1), "code": int64(500)},
		},
		{
			name:          "AttributesOnly_BodyUntouched",
			fields:        []Field{FieldAttributes},
			expectedBody:  map[string]any{"latency": math.Inf(-1), "msg": "slow"},
			expectedAttrs: map[string]any{"code": int64(500)},
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			ld := plog.NewLogs()
			lr := ld.ResourceLogs().AppendEmpty().ScopeLogs().AppendEmpty().LogRecords().AppendEmpty()
			require.NoError(t, lr.Body().FromRaw(map[string]any{"latency": math.Inf(-1), "msg": "slow"}))
			require.NoError(t, lr.Attributes().FromRaw(map[string]any{"ratio": math.Inf(1), "code": int64(500)}))

			_, err := newLogsProcessor(SignalConfig{Fields: testCase.fields}).processLogs(context.Background(), ld)
			require.NoError(t, err)

			assert.Equal(t, testCase.expectedBody, lr.Body().AsRaw())
			assert.Equal(t, testCase.expectedAttrs, lr.Attributes().AsRaw())
		})
	}
}

func TestProcessLogs_DuplicateKeys(t *testing.T) {
	testCases := []struct {
		name          string
		fields        []Field
		expectedBody  map[string]any
		expectedAttrs []string
	}{
		{
			name:          "BodyAndAttributes_LastKept",
			fields:        []Field{FieldBody, FieldAttributes},
			expectedBody:  map[string]any{"msg": "new"},
			expectedAttrs: []string{"code=500"},
		},
		{
			name:          "BodyOnly_AttributesUntouched",
			fields:        []Field{FieldBody},
			expectedBody:  map[string]any{"msg": "new"},
			expectedAttrs: []string{"code=400", "code=500"},
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			ld, err := (&plog.JSONUnmarshaler{}).UnmarshalLogs([]byte(`{"resourceLogs":[{"scopeLogs":[{"logRecords":[{
				"body":{"kvlistValue":{"values":[{"key":"msg","value":{"stringValue":"old"}},{"key":"msg","value":{"stringValue":"new"}}]}},
				"attributes":[{"key":"code","value":{"intValue":"400"}},{"key":"code","value":{"intValue":"500"}}]}]}]}]}`))
			require.NoError(t, err)
			lr := ld.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().At(0)

			_, err = newLogsProcessor(SignalConfig{Fields: testCase.fields}).processLogs(context.Background(), ld)
			require.NoError(t, err)

			assert.Equal(t, testCase.expectedBody, lr.Body().AsRaw())
			actualAttrs := []string{}
			for k, v := range lr.Attributes().All() {
				actualAttrs = append(actualAttrs, k+"="+v.AsString())
			}
			assert.Equal(t, testCase.expectedAttrs, actualAttrs)
		})
	}
}

func TestProcessTraces(t *testing.T) {
	testCases := []struct {
		name          string
		fields        []Field
		expectedAttrs map[string]any
		expectedScope map[string]any
	}{
		{
			name:          "AttributesAndScope_BothSanitized",
			fields:        []Field{FieldAttributes, FieldScope},
			expectedAttrs: map[string]any{"db.system": "postgres"},
			expectedScope: map[string]any{},
		},
		{
			name:          "ScopeOnly_AttributesUntouched",
			fields:        []Field{FieldScope},
			expectedAttrs: map[string]any{"db.rows": math.NaN(), "db.system": "postgres"},
			expectedScope: map[string]any{},
		},
		{
			name:          "AttributesOnly_ScopeUntouched",
			fields:        []Field{FieldAttributes},
			expectedAttrs: map[string]any{"db.system": "postgres"},
			expectedScope: map[string]any{"sample.rate": math.Inf(1)},
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			td := ptrace.NewTraces()
			ss := td.ResourceSpans().AppendEmpty().ScopeSpans().AppendEmpty()
			ss.Scope().Attributes().PutDouble("sample.rate", math.Inf(1))
			span := ss.Spans().AppendEmpty()
			require.NoError(t, span.Attributes().FromRaw(map[string]any{"db.rows": math.NaN(), "db.system": "postgres"}))

			_, err := newTracesProcessor(SignalConfig{Fields: testCase.fields}).processTraces(context.Background(), td)
			require.NoError(t, err)

			assertRawEqual(t, testCase.expectedAttrs, span.Attributes().AsRaw())
			assertRawEqual(t, testCase.expectedScope, ss.Scope().Attributes().AsRaw())
		})
	}
}

func assertRawEqual(t *testing.T, expected, actual map[string]any) {
	t.Helper()
	require.Len(t, actual, len(expected))
	for k, want := range expected {
		got := actual[k]
		if f, ok := want.(float64); ok && math.IsNaN(f) {
			g, isFloat := got.(float64)
			assert.True(t, isFloat && math.IsNaN(g), k)
			continue
		}
		assert.Equal(t, want, got, k)
	}
}
