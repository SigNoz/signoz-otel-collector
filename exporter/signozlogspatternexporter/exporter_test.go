package signozlogspatternexporter

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.opentelemetry.io/otel/sdk/metric/metricdata/metricdatatest"

	"github.com/SigNoz/signoz-otel-collector/constants"
	"github.com/SigNoz/signoz-otel-collector/exporter/signozlogspatternexporter/internal/metadatatest"
	"github.com/SigNoz/signoz-otel-collector/utils/fingerprint"
)

type fakeStore struct {
	failMappings  bool
	failTemplates int
	mappings      []mappingRow
	templates     []templateRow
	evolutions    []evolutionRow
}

func (s *fakeStore) insertMappings(_ context.Context, rows []mappingRow) error {
	if s.failMappings && len(rows) > 0 {
		return errors.New("clickhouse unavailable")
	}
	s.mappings = append(s.mappings, rows...)
	return nil
}

func (s *fakeStore) insertTemplates(_ context.Context, rows []templateRow) error {
	if s.failTemplates > 0 && len(rows) > 0 {
		s.failTemplates--
		return errors.New("clickhouse unavailable")
	}
	s.templates = append(s.templates, rows...)
	return nil
}

func (s *fakeStore) insertEvolutions(_ context.Context, rows []evolutionRow) error {
	s.evolutions = append(s.evolutions, rows...)
	return nil
}

func (s *fakeStore) close() error { return nil }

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

// mappedTemplates gives each mapped log ID the template of its pattern.
func mappedTemplates(st *fakeStore) map[string]string {
	templates := map[uint64]string{}
	for _, r := range st.templates {
		templates[r.id] = r.template
	}
	got := map[string]string{}
	for _, m := range st.mappings {
		got[m.logID] = templates[m.patternID]
	}
	return got
}

func rowPoints(written, failed [kindCount]int64) []metricdata.DataPoint[int64] {
	var out []metricdata.DataPoint[int64]
	for k := range kindCount {
		for r, v := range [resultCount]int64{written[k], failed[k]} {
			out = append(out, metricdata.DataPoint[int64]{
				Attributes: attribute.NewSet(attribute.String("kind", kindNames[k]), attribute.String("result", resultNames[r])),
				Value:      v,
			})
		}
	}
	return out
}

func TestPush(t *testing.T) {
	testCases := []struct {
		name           string
		batches        []plog.Logs
		wantMappings   map[string]string
		wantEvolutions int
		wantLines      int64
		wantNew        int64
		wantWidened    int64
		wantPatterns   int64
		wantWritten    [kindCount]int64
	}{
		{
			name:         "NewPattern_MappingAndTemplate",
			batches:      []plog.Logs{batch(line{logID: "a1", text: "disk sda full"})},
			wantMappings: map[string]string{"a1": "disk sda full"},
			wantLines:    1,
			wantNew:      1,
			wantPatterns: 1,
			wantWritten:  [kindCount]int64{1, 1, 0},
		},
		{
			name: "Widening_LaterLogGetsWiderPattern_Evolution",
			batches: []plog.Logs{
				batch(line{logID: "b1", text: "user 42 logged in"}),
				batch(line{logID: "b2", text: "user 7 logged in"}),
			},
			wantMappings:   map[string]string{"b1": "user 42 logged in", "b2": "user <*> logged in"},
			wantEvolutions: 1,
			wantLines:      2,
			wantNew:        1,
			wantWidened:    1,
			wantPatterns:   1,
			wantWritten:    [kindCount]int64{2, 2, 1},
		},
		{
			name:         "NoLogID_NoMapping",
			batches:      []plog.Logs{batch(line{text: "cache warmup done"}, line{logID: "c2", text: "cache warmup done"})},
			wantMappings: map[string]string{"c2": "cache warmup done"},
			wantLines:    2,
			wantNew:      1,
			wantPatterns: 1,
			wantWritten:  [kindCount]int64{1, 1, 0},
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			ctx := context.Background()
			st := &fakeStore{}
			tt := componenttest.NewTelemetry()
			t.Cleanup(func() { require.NoError(t, tt.Shutdown(ctx)) })
			e, err := newExporter(createDefaultConfig(), metadatatest.NewSettings(tt).TelemetrySettings, st)
			require.NoError(t, err)
			for _, b := range testCase.batches {
				require.NoError(t, e.push(ctx, b))
			}
			assert.Equal(t, testCase.wantMappings, mappedTemplates(st))
			for _, m := range st.mappings {
				assert.Equal(t, fingerprintOf(m.logID), m.fingerprint)
			}
			assert.Len(t, st.evolutions, testCase.wantEvolutions)
			metadatatest.AssertEqualSignozlogspatternexporterLines(t, tt, []metricdata.DataPoint[int64]{{Value: testCase.wantLines}}, metricdatatest.IgnoreTimestamp())
			metadatatest.AssertEqualSignozlogspatternexporterPatternChanges(t, tt, []metricdata.DataPoint[int64]{
				{Attributes: attribute.NewSet(attribute.String("kind", "new")), Value: testCase.wantNew},
				{Attributes: attribute.NewSet(attribute.String("kind", "widened")), Value: testCase.wantWidened},
			}, metricdatatest.IgnoreTimestamp())
			metadatatest.AssertEqualSignozlogspatternexporterPatternCount(t, tt, []metricdata.DataPoint[int64]{{Value: testCase.wantPatterns}}, metricdatatest.IgnoreTimestamp())
			metadatatest.AssertEqualSignozlogspatternexporterRows(t, tt, rowPoints(testCase.wantWritten, [kindCount]int64{}), metricdatatest.IgnoreTimestamp())
		})
	}
}

func TestPush_InsertFails(t *testing.T) {
	testCases := []struct {
		name          string
		failMappings  bool
		failTemplates int
		wantErr       bool
		wantMappings  map[string]string
		wantWritten   [kindCount]int64
		wantFailed    [kindCount]int64
	}{
		{
			name:         "MappingInsertFails_ErrorForRetry",
			failMappings: true,
			wantErr:      true,
			wantMappings: map[string]string{},
			wantWritten:  [kindCount]int64{0, 1, 0},
			wantFailed:   [kindCount]int64{2, 0, 0},
		},
		{
			name:          "TemplateInsertFails_NoError_TemplateWrittenWithNextBatch",
			failTemplates: 1,
			wantMappings:  map[string]string{"up-1": "queue drained", "up-2": "queue drained"},
			wantWritten:   [kindCount]int64{2, 1, 0},
			wantFailed:    [kindCount]int64{0, 1, 0},
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			ctx := context.Background()
			st := &fakeStore{failMappings: testCase.failMappings, failTemplates: testCase.failTemplates}
			tt := componenttest.NewTelemetry()
			t.Cleanup(func() { require.NoError(t, tt.Shutdown(ctx)) })
			e, err := newExporter(createDefaultConfig(), metadatatest.NewSettings(tt).TelemetrySettings, st)
			require.NoError(t, err)

			first := e.push(ctx, batch(line{logID: "up-1", text: "queue drained"}))
			second := e.push(ctx, batch(line{logID: "up-2", text: "queue drained"}))

			if testCase.wantErr {
				assert.Error(t, first)
				assert.Error(t, second)
			} else {
				assert.NoError(t, first)
				assert.NoError(t, second)
			}
			assert.Equal(t, testCase.wantMappings, mappedTemplates(st))
			metadatatest.AssertEqualSignozlogspatternexporterRows(t, tt, rowPoints(testCase.wantWritten, testCase.wantFailed), metricdatatest.IgnoreTimestamp())
		})
	}
}

// A widening written by another consumer while a failed evolution insert
// was in flight wins over the failed row when it is put back.
func TestWritePending_FailedEvolution_PutBackWithCurrentTarget(t *testing.T) {
	ctx := context.Background()
	st := &failOnceEvolutionStore{}
	e, err := newExporter(createDefaultConfig(), componenttest.NewNopTelemetrySettings(), st)
	require.NoError(t, err)
	e.link(1, 2)
	st.during = func() {
		e.mu.Lock()
		e.link(2, 3)
		clear(e.changes)
		e.mu.Unlock()
	}
	e.writePending(ctx, time.Unix(100, 0))
	assert.Equal(t, map[uint64]uint64{1: 3}, e.changes)
}

type failOnceEvolutionStore struct {
	fakeStore
	during func()
}

func (s *failOnceEvolutionStore) insertEvolutions(ctx context.Context, rows []evolutionRow) error {
	if s.during == nil {
		return s.fakeStore.insertEvolutions(ctx, rows)
	}
	s.during()
	s.during = nil
	return errors.New("clickhouse unavailable")
}

// Every evolution points at a pattern nothing else points away from, so a
// query needs one lookup, whatever order the consumers apply the links in.
func TestLink(t *testing.T) {
	testCases := []struct {
		name  string
		links [][2]uint64
	}{
		{name: "MinerOrder_OneHop", links: [][2]uint64{{1, 2}, {2, 3}}},
		{name: "ReverseOrder_OneHop", links: [][2]uint64{{2, 3}, {1, 2}}},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			e, err := newExporter(createDefaultConfig(), componenttest.NewNopTelemetrySettings(), &fakeStore{})
			require.NoError(t, err)
			for _, l := range testCase.links {
				e.link(l[0], l[1])
			}
			assert.Equal(t, map[uint64]uint64{1: 3, 2: 3}, e.forward)
			assert.Equal(t, map[uint64]uint64{1: 3, 2: 3}, e.changes)
		})
	}
}

func TestMessage(t *testing.T) {
	testCases := []struct {
		name string
		body func() pcommon.Value
		want string
	}{
		{name: "StringBody_Itself", body: func() pcommon.Value { return pcommon.NewValueStr("disk sda full") }, want: "disk sda full"},
		{name: "BytesBody_AsText", body: func() pcommon.Value {
			v := pcommon.NewValueBytes()
			v.Bytes().FromRaw([]byte("cache warmup done"))
			return v
		}, want: "cache warmup done"},
		{name: "MapBody_MessageKey", body: func() pcommon.Value {
			v := pcommon.NewValueMap()
			v.Map().PutStr("message", "user 42 logged in")
			v.Map().PutStr("level", "info")
			return v
		}, want: "user 42 logged in"},
		{name: "MapBody_NoMessageKey_Empty", body: func() pcommon.Value {
			v := pcommon.NewValueMap()
			v.Map().PutStr("status", "ok")
			return v
		}, want: ""},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			assert.Equal(t, testCase.want, message(testCase.body()))
		})
	}
}
