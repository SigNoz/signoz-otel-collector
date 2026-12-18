package signozlogspatternexporter

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.opentelemetry.io/otel/sdk/metric/metricdata/metricdatatest"

	"github.com/SigNoz/signoz-otel-collector/exporter/signozlogspatternexporter/internal/metadatatest"
	lp "github.com/SigNoz/signoz-otel-collector/pkg/logspattern"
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

// rows builds a processor output batch: two mappings, a template and an
// evolution, plus a record in another scope that the exporter ignores.
func rows() plog.Logs {
	ld, out := lp.NewBatch(lp.ScopeOut)
	for _, id := range []string{"up-1", "up-2"} {
		m := out.AppendEmpty()
		m.Attributes().PutStr(lp.AttrKind, lp.KindMapping)
		m.Attributes().PutStr(lp.AttrLogID, id)
		m.Attributes().PutStr(lp.AttrFingerprint, "fp-"+id)
		lp.PutUint(m, lp.AttrPatternID, 7)
		m.SetTimestamp(pcommon.Timestamp(1797539401_000000000))
	}
	tpl := out.AppendEmpty()
	tpl.Attributes().PutStr(lp.AttrKind, lp.KindTemplate)
	lp.PutUint(tpl, lp.AttrBucket, 1797539400)
	lp.PutUint(tpl, lp.AttrPatternID, 7)
	tpl.Body().SetStr("queue <*> drained")
	ev := out.AppendEmpty()
	ev.Attributes().PutStr(lp.AttrKind, lp.KindEvolution)
	lp.PutUint(ev, lp.AttrFromID, 6)
	lp.PutUint(ev, lp.AttrToID, 7)
	lp.PutUint(ev, lp.AttrWindow, 42)
	ld.ResourceLogs().At(0).ScopeLogs().AppendEmpty().LogRecords().AppendEmpty().Body().SetStr("not a row")
	return ld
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
		name          string
		failMappings  bool
		failTemplates int
		wantErr       bool
		wantTemplates int
		wantWritten   [kindCount]int64
		wantFailed    [kindCount]int64
	}{
		{name: "AllWritten", wantTemplates: 1, wantWritten: [kindCount]int64{2, 1, 1}},
		{name: "MappingInsertFails_ErrorForRetry", failMappings: true, wantErr: true, wantTemplates: 1, wantWritten: [kindCount]int64{0, 1, 1}, wantFailed: [kindCount]int64{2, 0, 0}},
		{name: "TemplateInsertFailsOnce_Retried", failTemplates: 1, wantTemplates: 1, wantWritten: [kindCount]int64{2, 1, 1}},
		{name: "TemplateInsertKeepsFailing_NoError_Dropped", failTemplates: insertRetries + 1, wantWritten: [kindCount]int64{2, 0, 1}, wantFailed: [kindCount]int64{0, 1, 0}},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			ctx := context.Background()
			st := &fakeStore{failMappings: testCase.failMappings, failTemplates: testCase.failTemplates}
			tt := componenttest.NewTelemetry()
			t.Cleanup(func() { require.NoError(t, tt.Shutdown(ctx)) })
			e, err := newExporter(createDefaultConfig(), metadatatest.NewSettings(tt).TelemetrySettings, st)
			require.NoError(t, err)

			err = e.push(ctx, rows())

			if testCase.wantErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}
			assert.Len(t, st.templates, testCase.wantTemplates)
			assert.Equal(t, []evolutionRow{{from: 6, to: 7, window: 42}}, st.evolutions)
			if !testCase.failMappings {
				assert.Equal(t, mappingRow{bucket: 1797539400, patternID: 7, fingerprint: "fp-up-1", ts: 1797539401_000000000, logID: "up-1"}, st.mappings[0])
			}
			metadatatest.AssertEqualSignozlogspatternexporterRows(t, tt, rowPoints(testCase.wantWritten, testCase.wantFailed), metricdatatest.IgnoreTimestamp())
		})
	}
}
