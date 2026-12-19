package signozlogspatternprocessor

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/consumer/consumertest"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.opentelemetry.io/otel/sdk/metric/metricdata/metricdatatest"

	"github.com/SigNoz/signoz-otel-collector/constants"
	lp "github.com/SigNoz/signoz-otel-collector/pkg/logspattern"
	"github.com/SigNoz/signoz-otel-collector/processor/signozlogspatternprocessor/internal/metadatatest"
	"github.com/SigNoz/signoz-otel-collector/utils/fingerprint"
)

type line struct {
	logID string
	text  string
}

// batch puts each line under its own resource, service.name = its log ID.
func batch(lines ...line) plog.Logs {
	ld := plog.NewLogs()
	for _, l := range lines {
		rl := ld.ResourceLogs().AppendEmpty()
		rl.Resource().Attributes().PutStr("service.name", "svc-"+l.logID)
		lr := rl.ScopeLogs().AppendEmpty().LogRecords().AppendEmpty()
		lr.Body().SetStr(l.text)
		if l.logID != "" {
			lr.Attributes().PutStr(constants.LogIDAttributeKey, l.logID)
		}
	}
	return ld
}

func fingerprintOf(logID string) string {
	return fingerprint.CalculateFingerprint(map[string]any{"service.name": "svc-" + logID}, fingerprint.ResourceHierarchy())
}

func rowsOf(t *testing.T, sink *consumertest.LogsSink, kind string) []plog.LogRecord {
	var out []plog.LogRecord
	for _, ld := range sink.AllLogs() {
		require.Equal(t, 1, ld.ResourceLogs().Len())
		require.Equal(t, 1, ld.ResourceLogs().At(0).ScopeLogs().Len())
		lrs := ld.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords()
		for i := 0; i < lrs.Len(); i++ {
			if lp.Str(lrs.At(i), lp.AttrKind) == kind {
				out = append(out, lrs.At(i))
			}
		}
	}
	return out
}

func TestConsumeLogs(t *testing.T) {
	testCases := []struct {
		name          string
		batches       []plog.Logs
		wantMappings  map[string]string
		wantWidenings int
		wantLines     int64
		wantNew       int64
		wantWidened   int64
		wantPatterns  int64
	}{
		{
			name:         "NewPattern_MappingAndChange",
			batches:      []plog.Logs{batch(line{logID: "a1", text: "disk sda full"})},
			wantMappings: map[string]string{"a1": "disk sda full"},
			wantLines:    1,
			wantNew:      1,
			wantPatterns: 1,
		},
		{
			name: "Widening_LaterLogGetsWiderPattern_ChangeFromOldID",
			batches: []plog.Logs{
				batch(line{logID: "b1", text: "user 42 logged in"}),
				batch(line{logID: "b2", text: "user 7 logged in"}),
			},
			wantMappings:  map[string]string{"b1": "user 42 logged in", "b2": "user <*> logged in"},
			wantWidenings: 1,
			wantLines:     2,
			wantNew:       1,
			wantWidened:   1,
			wantPatterns:  1,
		},
		{
			name:         "NoLogID_NoMapping",
			batches:      []plog.Logs{batch(line{text: "cache warmup done"}, line{logID: "c2", text: "cache warmup done"})},
			wantMappings: map[string]string{"c2": "cache warmup done"},
			wantLines:    2,
			wantNew:      1,
			wantPatterns: 1,
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			sink := &consumertest.LogsSink{}
			tt := componenttest.NewTelemetry()
			t.Cleanup(func() { require.NoError(t, tt.Shutdown(context.Background())) })
			p, err := newProcessor(createDefaultConfig(), metadatatest.NewSettings(tt).TelemetrySettings, sink)
			require.NoError(t, err)
			for _, b := range testCase.batches {
				require.NoError(t, p.ConsumeLogs(context.Background(), b))
			}
			templates := map[uint64]string{}
			widenings := 0
			for _, lr := range rowsOf(t, sink, lp.KindChange) {
				templates[lp.Uint(lr, lp.AttrPatternID)] = lr.Body().Str()
				if lp.Uint(lr, lp.AttrFromID) != 0 {
					widenings++
				}
			}
			got := map[string]string{}
			for _, lr := range rowsOf(t, sink, lp.KindMapping) {
				got[lp.Str(lr, lp.AttrLogID)] = templates[lp.Uint(lr, lp.AttrPatternID)]
				assert.Equal(t, fingerprintOf(lp.Str(lr, lp.AttrLogID)), lp.Str(lr, lp.AttrFingerprint))
			}
			assert.Equal(t, testCase.wantMappings, got)
			assert.Equal(t, testCase.wantWidenings, widenings)
			metadatatest.AssertEqualSignozlogspatternprocessorLines(t, tt, []metricdata.DataPoint[int64]{{Value: testCase.wantLines}}, metricdatatest.IgnoreTimestamp())
			metadatatest.AssertEqualSignozlogspatternprocessorPatternChanges(t, tt, []metricdata.DataPoint[int64]{
				{Attributes: attribute.NewSet(attribute.String("kind", "new")), Value: testCase.wantNew},
				{Attributes: attribute.NewSet(attribute.String("kind", "widened")), Value: testCase.wantWidened},
			}, metricdatatest.IgnoreTimestamp())
			metadatatest.AssertEqualSignozlogspatternprocessorPatternCount(t, tt, []metricdata.DataPoint[int64]{{Value: testCase.wantPatterns}}, metricdatatest.IgnoreTimestamp())
		})
	}
}

func TestConsumeLogs_RowsCarryInstanceID(t *testing.T) {
	testCases := []struct {
		name     string
		instance string
	}{
		{name: "ServiceInstanceIDSet_ThatID", instance: "collector-7"},
		{name: "NoServiceInstanceID_RandomID"},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			settings := componenttest.NewNopTelemetrySettings()
			if testCase.instance != "" {
				settings.Resource.Attributes().PutStr("service.instance.id", testCase.instance)
			}
			sink := &consumertest.LogsSink{}
			p, err := newProcessor(createDefaultConfig(), settings, sink)
			require.NoError(t, err)

			require.NoError(t, p.ConsumeLogs(context.Background(), batch(line{logID: "e1", text: "job 9 queued"})))

			changes := rowsOf(t, sink, lp.KindChange)
			mappings := rowsOf(t, sink, lp.KindMapping)
			require.Len(t, changes, 1)
			require.Len(t, mappings, 1)
			got := lp.Str(changes[0], lp.AttrInstanceID)
			assert.NotEmpty(t, got)
			if testCase.instance != "" {
				assert.Equal(t, testCase.instance, got)
			}
			assert.Equal(t, got, lp.Str(mappings[0], lp.AttrInstanceID))
			assert.NotZero(t, changes[0].Timestamp())
		})
	}
}
