package metadataexporter

import (
	"context"
	"math"
	"strings"
	"testing"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore/to"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/exporter/exportertest"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pipeline"
	"go.uber.org/zap"

	"github.com/SigNoz/signoz-otel-collector/exporter/metadataexporter/internal/fieldvalues"
	"github.com/SigNoz/signoz-otel-collector/exporter/metadataexporter/internal/metadata"
	"github.com/SigNoz/signoz-otel-collector/utils"
)

// The field keys writer walks JSON bodies itself. It must find the same keys
// with the same data types as the JSON writer, so that the body keys do not
// change when field_keys_v2 replaces field_keys.
func TestBodyKeysMatchTheJSONWriter(t *testing.T) {
	deep := map[string]any{"leaf": "too deep"}
	for i := 0; i < 12; i++ {
		deep = map[string]any{"d": deep}
	}
	testCases := []struct {
		name string
		body map[string]any
	}{
		{
			name: "NestedObjectsAndArrays",
			body: map[string]any{
				"_p": "F",
				"array_objects": []any{
					map[string]any{"a": "Processing event"},
					map[string]any{"x.y": false},
					map[string]any{"p": map[string]any{"q": 65}},
					map[string]any{
						"nested": []any{map[string]any{"inside_a": 0.4986468944784865}, map[string]any{"inside_b": "I am String"}},
						"inbox":  []any{"hello", 4.5669},
					},
				},
				"array_primitives_mixed":               []any{10, "Webhook sent", false, 0.9155561531002926},
				"nested_arrays":                        []any{"a", []any{"b"}},
				"details":                              map[string]any{"game": map[string]any{"is_game": "false", "play_time_hours": 5.5, "beta-tester": true}},
				"log_processed":                        map[string]any{"level": "DEBUG", "message": "Processing event"},
				"message":                              "under valorant 3",
				"empty":                                "",
				"long":                                 strings.Repeat("x", 300),
				"0f8fad5b-d9cb-469f-a165-70867728950e": "an id as a key",
			},
		},
		{
			name: "PathBelowDepthLimit",
			body: map[string]any{"deep": deep, "ok": "yes"},
		},
		{
			name: "ScalarAndArrayTypes",
			body: map[string]any{
				"count":         int64(3),
				"ratio":         0.5,
				"nan":           math.NaN(),
				"flag":          true,
				"empty":         "",
				"message":       map[string]any{"text": "a message that is a map"},
				"objects":       []any{map[string]any{"sku": "a1"}, map[string]any{"qty": int64(2)}},
				"mixed":         []any{map[string]any{"sku": "a1"}, "x"},
				"ints":          []any{int64(1), int64(2)},
				"floats":        []any{int64(1), 2.5},
				"bools":         []any{true, false},
				"nan_array":     []any{math.NaN()},
				"empty_strings": []any{"", ""},
				"nulls":         []any{nil, nil},
				"none":          []any{},
				"then_nested":   []any{map[string]any{"before": "walked"}, []any{"b"}, map[string]any{"after": "not walked"}},
				"empty_objects": []any{map[string]any{}},
			},
		},
	}
	cfg := JSONConfig{MaxDepthTraverse: to.Ptr(defaultJSONMaxDepthTraverse), MaxArrayElementsAllowed: to.Ptr(defaultJSONMaxArrayElementsAllowed), MaxKeysAtLevel: to.Ptr(defaultJSONMaxKeysAtLevel)}
	limits := fieldvalues.BodyJSONLimits{MaxDepthTraverse: *cfg.MaxDepthTraverse, MaxArrayElementsAllowed: *cfg.MaxArrayElementsAllowed, MaxKeysAtLevel: *cfg.MaxKeysAtLevel}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			body := pcommon.NewValueMap()
			require.NoError(t, body.Map().FromRaw(testCase.body))

			jsonWriter := newTestWriter(t, cfg)
			jsonWriter.logger = zap.NewNop()
			types := &typesAccumulator{}
			_, err := jsonWriter.walkNode(context.Background(), "", body, 0, utils.TagTypeBodyField, 0, types, newTestValueAccumulator(t))
			require.NoError(t, err)

			want := map[string]struct{}{}
			types.types.Range(func(path, set any) bool {
				for _, dataType := range set.(*typesConcurrentSet).Keys() {
					want[path.(string)+" "+string(dataType)] = struct{}{}
				}
				return true
			})
			require.NotEmpty(t, want)
			keys := map[string]struct{}{}
			for _, k := range fieldvalues.BodyKeys(body, limits) {
				keys[k] = struct{}{}
			}
			assert.Equal(t, want, keys)
		})
	}
}

func TestFieldKeysWriterIsCreatedWhenEnabled(t *testing.T) {
	testCases := []struct {
		name    string
		enabled bool
		signal  pipeline.Signal
		want    bool
	}{
		{name: "Logs_Enabled", enabled: true, signal: pipeline.SignalLogs, want: true},
		{name: "Traces_Enabled", enabled: true, signal: pipeline.SignalTraces, want: true},
		{name: "Metrics_Enabled", enabled: true, signal: pipeline.SignalMetrics, want: true},
		{name: "Logs_Default", enabled: false, signal: pipeline.SignalLogs, want: false},
		{name: "Traces_Default", enabled: false, signal: pipeline.SignalTraces, want: false},
		{name: "Metrics_Default", enabled: false, signal: pipeline.SignalMetrics, want: false},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			cfg := createDefaultConfig().(*Config)
			cfg.Enabled = true
			if testCase.enabled {
				cfg.FieldValues.Enabled = true
			}
			e, err := newMetadataExporter(context.Background(), *cfg, exportertest.NewNopSettings(metadata.Type), testCase.signal)
			require.NoError(t, err)
			assert.Equal(t, testCase.want, e.fieldKeys != nil)
			require.NoError(t, e.Shutdown(context.Background()))
		})
	}
}
