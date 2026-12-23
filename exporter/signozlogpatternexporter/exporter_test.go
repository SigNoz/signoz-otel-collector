package signozlogpatternexporter

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.opentelemetry.io/otel/sdk/metric/metricdata/metricdatatest"

	"github.com/SigNoz/signoz-otel-collector/exporter/signozlogpatternexporter/internal/metadata"
	"github.com/SigNoz/signoz-otel-collector/exporter/signozlogpatternexporter/internal/metadatatest"
	lp "github.com/SigNoz/signoz-otel-collector/pkg/logpattern"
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

type mapping struct {
	logID     string
	patternID uint64
	template  string
	ts        uint64
}

type change struct {
	from, to uint64
	template string
	ts       uint64
}

// batch builds a processor output batch, plus a record in another scope that
// the exporter ignores.
func batch(changes []change, mappings []mapping) plog.Logs {
	ld, out := lp.NewBatch(lp.ScopeOut)
	for _, c := range changes {
		r := out.AppendEmpty()
		r.Attributes().PutStr(lp.AttrKind, lp.KindChange)
		lp.PutUint(r, lp.AttrFromID, c.from)
		lp.PutUint(r, lp.AttrPatternID, c.to)
		r.Body().SetStr(c.template)
		r.SetTimestamp(pcommon.Timestamp(c.ts))
	}
	for _, m := range mappings {
		r := out.AppendEmpty()
		r.Attributes().PutStr(lp.AttrKind, lp.KindMapping)
		r.Attributes().PutStr(lp.AttrLogID, m.logID)
		r.Attributes().PutStr(lp.AttrFingerprint, "fp-"+m.logID)
		lp.PutUint(r, lp.AttrPatternID, m.patternID)
		r.SetTimestamp(pcommon.Timestamp(m.ts))
		r.Body().SetStr(m.template)
	}
	ld.ResourceLogs().At(0).ScopeLogs().AppendEmpty().LogRecords().AppendEmpty().Body().SetStr("not a row")
	return ld
}

// rows: pattern 6 is new, widens to 7, and two logs map to 7.
func rows() plog.Logs {
	return batch(
		[]change{{to: 6, template: "queue 3 drained", ts: 1797539402_000000000}, {from: 6, to: 7, template: "queue <*> drained", ts: 1797539403_000000000}},
		[]mapping{{logID: "up-1", patternID: 7, template: "queue <*> drained", ts: 1797539401_000000000}, {logID: "up-2", patternID: 7, template: "queue <*> drained", ts: 1797539405_000000000}},
	)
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
		wantTemplates []templateRow
		wantWritten   [kindCount]int64
		wantFailed    [kindCount]int64
	}{
		{name: "AllWritten", wantTemplates: []templateRow{{bucket: 1797539400, id: 7, template: "queue <*> drained"}}, wantWritten: [kindCount]int64{2, 1, 1}},
		{name: "MappingInsertFails_ErrorForRetry", failMappings: true, wantErr: true, wantTemplates: []templateRow{{bucket: 1797539400, id: 7, template: "queue <*> drained"}}, wantWritten: [kindCount]int64{0, 1, 1}, wantFailed: [kindCount]int64{2, 0, 0}},
		{name: "TemplateInsertFailsOnce_Retried", failTemplates: 1, wantTemplates: []templateRow{{bucket: 1797539400, id: 7, template: "queue <*> drained"}}, wantWritten: [kindCount]int64{2, 1, 1}},
		{name: "TemplateInsertKeepsFailing_NoError_Dropped", failTemplates: insertRetries + 1, wantWritten: [kindCount]int64{2, 0, 1}, wantFailed: [kindCount]int64{0, 1, 0}},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			ctx := context.Background()
			st := &fakeStore{failMappings: testCase.failMappings, failTemplates: testCase.failTemplates}
			tt := componenttest.NewTelemetry()
			t.Cleanup(func() { require.NoError(t, tt.Shutdown(ctx)) })
			e, err := newExporter(component.NewID(metadata.Type), createDefaultConfig(), metadatatest.NewSettings(tt).TelemetrySettings, st)
			require.NoError(t, err)

			err = e.push(ctx, rows())

			if testCase.wantErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}
			assert.Equal(t, testCase.wantTemplates, st.templates)
			assert.Equal(t, []evolutionRow{{from: 6, to: 7, ts: 1797539403_000000000}}, st.evolutions)
			if !testCase.failMappings {
				require.Len(t, st.mappings, 2)
				assert.Equal(t, mappingRow{bucket: 1797539400, patternID: 7, fingerprint: "fp-up-1", ts: 1797539401_000000000, logID: "up-1"}, st.mappings[0])
			}
			metadatatest.AssertEqualSignozlogpatternexporterRows(t, tt, rowPoints(testCase.wantWritten, testCase.wantFailed), metricdatatest.IgnoreTimestamp())
		})
	}
}

func TestPush_TemplatePerBucket(t *testing.T) {
	testCases := []struct {
		name          string
		failFirst     int
		next          [][]mapping
		wantTemplates []templateRow
	}{
		{name: "SameBucket_NoTemplateAgain", next: [][]mapping{{{logID: "b-1", patternID: 7, template: "queue <*> drained", ts: 1797539500_000000000}}}},
		{name: "FirstInsertDropped_TemplateAgain", failFirst: insertRetries + 1, next: [][]mapping{{{logID: "b-1", patternID: 7, template: "queue <*> drained", ts: 1797539500_000000000}}}, wantTemplates: []templateRow{{bucket: 1797539400, id: 7, template: "queue <*> drained"}}},
		{name: "NextBucket_NewTemplate", next: [][]mapping{{{logID: "b-2", patternID: 7, template: "queue <*> drained", ts: 1797541300_000000000}}}, wantTemplates: []templateRow{{bucket: 1797541200, id: 7, template: "queue <*> drained"}}},
		{name: "OldPatternID_TextFromMapping", next: [][]mapping{{{logID: "b-3", patternID: 6, template: "queue 3 drained", ts: 1797541300_000000000}}}, wantTemplates: []templateRow{{bucket: 1797541200, id: 6, template: "queue 3 drained"}}},
		{name: "SameBatch_OneTemplatePerNewBucket", next: [][]mapping{{{logID: "b-4", patternID: 7, template: "queue <*> drained", ts: 1797541300_000000000}, {logID: "b-5", patternID: 7, template: "queue <*> drained", ts: 1797539500_000000000}, {logID: "b-6", patternID: 7, template: "queue <*> drained", ts: 1797541400_000000000}}}, wantTemplates: []templateRow{{bucket: 1797541200, id: 7, template: "queue <*> drained"}}},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			ctx := context.Background()
			st := &fakeStore{failTemplates: testCase.failFirst}
			e, err := newExporter(component.NewID(metadata.Type), createDefaultConfig(), componenttest.NewNopTelemetrySettings(), st)
			require.NoError(t, err)
			require.NoError(t, e.push(ctx, rows()))
			st.templates = nil

			for _, next := range testCase.next {
				require.NoError(t, e.push(ctx, batch(nil, next)))
			}

			assert.Equal(t, testCase.wantTemplates, st.templates)
		})
	}
}
