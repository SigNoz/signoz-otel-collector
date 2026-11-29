package signozclickhousemetrics

import (
	"math"
	"testing"
	"time"

	pkgfingerprint "github.com/SigNoz/signoz-otel-collector/internal/common/fingerprint"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest"
)

func TestBatch_addMetadata(t *testing.T) {

	var (
		baseTimestamp  = time.Now().UnixMilli() - (24 * 60 * 60 * 1000) // now() - 1 day
		unsetTimestamp = int64(math.MaxInt64)                           // sentinel for "not provided"
	)

	tests := []struct {
		name            string
		metricName      string
		metricDesc      string
		metricUnit      string
		metricType      pmetric.MetricType
		temporality     pmetric.AggregationTemporality
		isMonotonic     bool
		setupAttrs      func() pcommon.Map
		fingerprintType pkgfingerprint.FingerprintType
		firstSeen       int64
		lastSeen        int64
		validate        func(t *testing.T, b *batch)
	}{
		{
			name:        "default timestamps when MaxInt64",
			metricName:  "test.metric",
			metricDesc:  "Test description",
			metricUnit:  "ms",
			metricType:  pmetric.MetricTypeGauge,
			temporality: pmetric.AggregationTemporalityUnspecified,
			isMonotonic: false,
			setupAttrs: func() pcommon.Map {
				attrs := pcommon.NewMap()
				attrs.PutStr("service.name", "test-service")
				return attrs
			},
			fingerprintType: pkgfingerprint.PointFingerprintType,
			firstSeen:       unsetTimestamp,
			lastSeen:        unsetTimestamp,
			validate: func(t *testing.T, b *batch) {
				require.Len(t, b.metadata, 1)
				m := b.metadata[0]

				// Timestamps should be set to now
				assert.Greater(t, m.firstReportedUnixMilli, baseTimestamp)
				assert.Less(t, m.firstReportedUnixMilli, time.Now().UnixMilli()+5000)
				assert.Equal(t, m.firstReportedUnixMilli, m.lastReportedUnixMilli, "first and last should be equal when defaulted")

				// Metric properties
				assert.Equal(t, "test.metric", m.metricName)
				assert.Equal(t, "Test description", m.description)
				assert.Equal(t, "ms", m.unit)
				assert.Equal(t, pmetric.MetricTypeGauge, m.typ)
				assert.Equal(t, pmetric.AggregationTemporalityUnspecified, m.temporality)
				assert.False(t, m.isMonotonic)

				// Attribute properties
				assert.Equal(t, "service.name", m.attrName)
				assert.Equal(t, "test-service", m.attrStringValue)
				assert.Equal(t, "point", m.attrType)
				assert.Equal(t, pcommon.ValueTypeStr, m.attrDatatype)
			},
		},
		{
			name:        "normal timestamps preserved",
			metricName:  "test.metric",
			metricDesc:  "Test description",
			metricUnit:  "ms",
			metricType:  pmetric.MetricTypeGauge,
			temporality: pmetric.AggregationTemporalityUnspecified,
			isMonotonic: false,
			setupAttrs: func() pcommon.Map {
				attrs := pcommon.NewMap()
				attrs.PutStr("service.name", "test-service")
				return attrs
			},
			fingerprintType: pkgfingerprint.PointFingerprintType,
			firstSeen:       baseTimestamp,
			lastSeen:        baseTimestamp + 1000,
			validate: func(t *testing.T, b *batch) {
				require.Len(t, b.metadata, 1)
				m := b.metadata[0]

				// Timestamps should match exactly
				assert.Equal(t, baseTimestamp, m.firstReportedUnixMilli)
				assert.Equal(t, baseTimestamp+1000, m.lastReportedUnixMilli)

				// Basic properties
				assert.Equal(t, "test.metric", m.metricName)
				assert.Equal(t, "service.name", m.attrName)
			},
		},
		{
			name:        "all attributes added to metadata",
			metricName:  "test.metric",
			metricDesc:  "Test description",
			metricUnit:  "ms",
			metricType:  pmetric.MetricTypeGauge,
			temporality: pmetric.AggregationTemporalityUnspecified,
			isMonotonic: false,
			setupAttrs: func() pcommon.Map {
				attrs := pcommon.NewMap()
				attrs.PutStr("service.name", "test-service")
				attrs.PutStr("env", "prod")
				attrs.PutStr("host", "host1")
				attrs.PutStr("region", "us-west")
				return attrs
			},
			fingerprintType: pkgfingerprint.PointFingerprintType,
			firstSeen:       baseTimestamp,
			lastSeen:        baseTimestamp + 1000,
			validate: func(t *testing.T, b *batch) {
				require.Len(t, b.metadata, 4, "should have one entry per attribute")

				// Collect all attribute names and values
				attrMap := make(map[string]string)
				for _, m := range b.metadata {
					// All should have same metric properties
					assert.Equal(t, "test.metric", m.metricName)
					assert.Equal(t, baseTimestamp, m.firstReportedUnixMilli)
					assert.Equal(t, baseTimestamp+1000, m.lastReportedUnixMilli)
					assert.Equal(t, "point", m.attrType)

					attrMap[m.attrName] = m.attrStringValue
				}

				// Verify all attributes are present
				assert.Equal(t, "test-service", attrMap["service.name"])
				assert.Equal(t, "prod", attrMap["env"])
				assert.Equal(t, "host1", attrMap["host"])
				assert.Equal(t, "us-west", attrMap["region"])
			},
		},
		{
			name:        "point fingerprint type",
			metricName:  "test.metric",
			metricDesc:  "Test description",
			metricUnit:  "ms",
			metricType:  pmetric.MetricTypeGauge,
			temporality: pmetric.AggregationTemporalityUnspecified,
			isMonotonic: false,
			setupAttrs: func() pcommon.Map {
				attrs := pcommon.NewMap()
				attrs.PutStr("service.name", "test-service")
				return attrs
			},
			fingerprintType: pkgfingerprint.PointFingerprintType,
			firstSeen:       baseTimestamp,
			lastSeen:        baseTimestamp + 1000,
			validate: func(t *testing.T, b *batch) {
				require.Len(t, b.metadata, 1)
				assert.Equal(t, "point", b.metadata[0].attrType)
			},
		},
		{
			name:        "resource fingerprint type",
			metricName:  "test.metric",
			metricDesc:  "Test description",
			metricUnit:  "ms",
			metricType:  pmetric.MetricTypeGauge,
			temporality: pmetric.AggregationTemporalityUnspecified,
			isMonotonic: false,
			setupAttrs: func() pcommon.Map {
				attrs := pcommon.NewMap()
				attrs.PutStr("service.name", "test-service")
				return attrs
			},
			fingerprintType: pkgfingerprint.ResourceFingerprintType,
			firstSeen:       baseTimestamp,
			lastSeen:        baseTimestamp + 1000,
			validate: func(t *testing.T, b *batch) {
				require.Len(t, b.metadata, 1)
				assert.Equal(t, "resource", b.metadata[0].attrType)
			},
		},
		{
			name:        "scope fingerprint type",
			metricName:  "test.metric",
			metricDesc:  "Test description",
			metricUnit:  "ms",
			metricType:  pmetric.MetricTypeGauge,
			temporality: pmetric.AggregationTemporalityUnspecified,
			isMonotonic: false,
			setupAttrs: func() pcommon.Map {
				attrs := pcommon.NewMap()
				attrs.PutStr("scope.name", "test-scope")
				return attrs
			},
			fingerprintType: pkgfingerprint.ScopeFingerprintType,
			firstSeen:       baseTimestamp,
			lastSeen:        baseTimestamp + 1000,
			validate: func(t *testing.T, b *batch) {
				require.Len(t, b.metadata, 1)
				assert.Equal(t, "scope", b.metadata[0].attrType)
			},
		},
		{
			name:        "duplicates collapse, distinct values preserved",
			metricName:  "test.metric",
			metricDesc:  "Test description",
			metricUnit:  "ms",
			metricType:  pmetric.MetricTypeGauge,
			temporality: pmetric.AggregationTemporalityUnspecified,
			isMonotonic: false,
			setupAttrs: func() pcommon.Map {
				attrs := pcommon.NewMap()
				attrs.PutStr("service.name", "test-service")
				attrs.PutStr("env", "prod")
				return attrs
			},
			fingerprintType: pkgfingerprint.PointFingerprintType,
			firstSeen:       baseTimestamp,
			lastSeen:        baseTimestamp + 1000,
			validate: func(t *testing.T, b *batch) {
				// first call (from harness): 2 entries
				require.Len(t, b.metadata, 2)

				// identical identities, wider window: collapses and only widens first/last
				attrs := pcommon.NewMap()
				attrs.PutStr("service.name", "test-service")
				attrs.PutStr("env", "prod")
				fp := pkgfingerprint.NewFingerprint(pkgfingerprint.PointFingerprintType, 0, attrs, nil)
				b.addMetadata("test.metric", "Test description", "ms",
					pmetric.MetricTypeGauge, pmetric.AggregationTemporalityUnspecified,
					false, fp, baseTimestamp-500, baseTimestamp+2000)
				require.Len(t, b.metadata, 2, "identical metadata identities must collapse")
				for _, m := range b.metadata {
					assert.Equal(t, baseTimestamp-500, m.firstReportedUnixMilli, "first reported widens to the earliest")
					assert.Equal(t, baseTimestamp+2000, m.lastReportedUnixMilli, "last reported widens to the latest")
				}

				// regression guard for signoz#9787: value-blind dedup must not drop distinct attribute values
				attrs2 := pcommon.NewMap()
				attrs2.PutStr("service.name", "other-service")
				attrs2.PutStr("env", "prod") // duplicate identity, collapses
				fp2 := pkgfingerprint.NewFingerprint(pkgfingerprint.PointFingerprintType, 0, attrs2, nil)
				b.addMetadata("test.metric", "Test description", "ms",
					pmetric.MetricTypeGauge, pmetric.AggregationTemporalityUnspecified,
					false, fp2, baseTimestamp, baseTimestamp+1000)
				require.Len(t, b.metadata, 3, "a distinct attribute value must add a row")

				serviceValues := map[string]bool{}
				for _, m := range b.metadata {
					if m.attrName == "service.name" {
						serviceValues[m.attrStringValue] = true
					}
				}
				assert.True(t, serviceValues["test-service"])
				assert.True(t, serviceValues["other-service"], "distinct service.name value must be preserved")
			},
		},
		{
			name:        "various attribute data types",
			metricName:  "test.metric",
			metricDesc:  "Test description",
			metricUnit:  "ms",
			metricType:  pmetric.MetricTypeGauge,
			temporality: pmetric.AggregationTemporalityUnspecified,
			isMonotonic: false,
			setupAttrs: func() pcommon.Map {
				attrs := pcommon.NewMap()
				attrs.PutStr("str_attr", "value")
				attrs.PutInt("int_attr", 42)
				attrs.PutBool("bool_attr", true)
				attrs.PutDouble("double_attr", 3.14)
				return attrs
			},
			fingerprintType: pkgfingerprint.PointFingerprintType,
			firstSeen:       baseTimestamp,
			lastSeen:        baseTimestamp + 1000,
			validate: func(t *testing.T, b *batch) {
				require.Len(t, b.metadata, 4)

				// Create map for easy lookup
				attrTypeMap := make(map[string]pcommon.ValueType)
				for _, m := range b.metadata {
					attrTypeMap[m.attrName] = m.attrDatatype
				}

				assert.Equal(t, pcommon.ValueTypeStr, attrTypeMap["str_attr"])
				assert.Equal(t, pcommon.ValueTypeInt, attrTypeMap["int_attr"])
				assert.Equal(t, pcommon.ValueTypeBool, attrTypeMap["bool_attr"])
				assert.Equal(t, pcommon.ValueTypeDouble, attrTypeMap["double_attr"])
			},
		},
		{
			name:        "empty fingerprint attributes",
			metricName:  "test.metric",
			metricDesc:  "Test description",
			metricUnit:  "ms",
			metricType:  pmetric.MetricTypeGauge,
			temporality: pmetric.AggregationTemporalityUnspecified,
			isMonotonic: false,
			setupAttrs: func() pcommon.Map {
				return pcommon.NewMap() // empty attributes
			},
			fingerprintType: pkgfingerprint.PointFingerprintType,
			firstSeen:       baseTimestamp,
			lastSeen:        baseTimestamp + 1000,
			validate: func(t *testing.T, b *batch) {
				require.Len(t, b.metadata, 0, "should have no metadata entries for empty attributes")
			},
		},
		{
			name:        "metric type sum with monotonic",
			metricName:  "test.counter",
			metricDesc:  "Test counter",
			metricUnit:  "1",
			metricType:  pmetric.MetricTypeSum,
			temporality: pmetric.AggregationTemporalityCumulative,
			isMonotonic: true,
			setupAttrs: func() pcommon.Map {
				attrs := pcommon.NewMap()
				attrs.PutStr("service.name", "test-service")
				return attrs
			},
			fingerprintType: pkgfingerprint.PointFingerprintType,
			firstSeen:       baseTimestamp,
			lastSeen:        baseTimestamp + 1000,
			validate: func(t *testing.T, b *batch) {
				require.Len(t, b.metadata, 1)
				m := b.metadata[0]

				assert.Equal(t, pmetric.MetricTypeSum, m.typ)
				assert.Equal(t, pmetric.AggregationTemporalityCumulative, m.temporality)
				assert.True(t, m.isMonotonic)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := newBatch(zaptest.NewLogger(t), nil, 0, 0, 0)
			attrs := tt.setupAttrs()
			fp := pkgfingerprint.NewFingerprint(tt.fingerprintType, 0, attrs, nil)

			b.addMetadata(tt.metricName, tt.metricDesc, tt.metricUnit,
				tt.metricType, tt.temporality, tt.isMonotonic,
				fp, tt.firstSeen, tt.lastSeen)

			tt.validate(t, b)
		})
	}
}

func Test_planTimeSeries(t *testing.T) {
	bucketStart := time.Date(2026, 9, 22, 10, 0, 0, 0, time.UTC).UnixMilli()
	midBucket := bucketStart + 20*time.Minute.Milliseconds()
	lastMilliOfBucket := bucketStart + time.Hour.Milliseconds() - 1

	pointAttrs := pcommon.NewMap()
	pointAttrs.PutStr("host", "a")
	point := pkgfingerprint.NewFingerprint(pkgfingerprint.PointFingerprintType, 0, pointAttrs, map[string]string{"__temporality__": "Unspecified"})
	scopeAttrs := map[string]string{"__scope.name__": "test"}
	resourceAttrs := map[string]string{"service.name": "svc"}
	reduced := &reducedSeries{fingerprint: 77, point: point, scope: point, resource: point}

	row := ts{metricName: "http.requests", fingerprint: 42, unixMilli: bucketStart + 5*time.Minute.Milliseconds()}

	plan := func(b *batch, nowMilli int64, reducer *reducer, reduced *reducedSeries) {
		b.nowMilli = nowMilli
		b.planTimeSeries(row, point, scopeAttrs, resourceAttrs, reducer, reduced)
	}
	newTestBatch := func(exp *clickhouseMetricsExporter) *batch {
		return newBatch(zap.NewNop(), exp.timeSeriesTimeBucketedSet, 0, 0, 0)
	}

	type wantRow struct {
		isReduced    bool
		writeCurrent bool
		writeNext    bool
	}

	testCases := []struct {
		name    string
		enabled bool
		run     func(exp *clickhouseMetricsExporter) *batch
		want    []wantRow
	}{
		{
			name: "Disabled_RepeatInBatch_EveryRowBuilt",
			run: func(exp *clickhouseMetricsExporter) *batch {
				b := newTestBatch(exp)
				plan(b, midBucket, nil, nil)
				plan(b, midBucket, nil, nil)
				return b
			},
			want: []wantRow{{}, {}},
		},
		{
			name: "Disabled_Reduced_OneReducedRowPerReducer",
			run: func(exp *clickhouseMetricsExporter) *batch {
				b := newTestBatch(exp)
				r := &reducer{}
				plan(b, midBucket, r, reduced)
				plan(b, midBucket, r, reduced)
				return b
			},
			want: []wantRow{{}, {isReduced: true}, {}},
		},
		{
			name:    "Enabled_FirstSeen_WritesCurrent",
			enabled: true,
			run: func(exp *clickhouseMetricsExporter) *batch {
				b := newTestBatch(exp)
				plan(b, midBucket, nil, nil)
				return b
			},
			want: []wantRow{{writeCurrent: true}},
		},
		{
			name:    "Enabled_RepeatInBatch_PlannedOnce",
			enabled: true,
			run: func(exp *clickhouseMetricsExporter) *batch {
				b := newTestBatch(exp)
				plan(b, midBucket, nil, nil)
				plan(b, midBucket, nil, nil)
				return b
			},
			want: []wantRow{{writeCurrent: true}},
		},
		{
			name:    "Enabled_Applied_NoRow",
			enabled: true,
			run: func(exp *clickhouseMetricsExporter) *batch {
				first := newTestBatch(exp)
				plan(first, midBucket, nil, nil)
				exp.timeSeriesTimeBucketedSet.Apply(writtenTimeSeriesIDs(first.ts))
				second := newTestBatch(exp)
				plan(second, midBucket, nil, nil)
				return second
			},
			want: nil,
		},
		{
			name:    "Enabled_Applied_InPreWriteWindow_WritesNext",
			enabled: true,
			run: func(exp *clickhouseMetricsExporter) *batch {
				first := newTestBatch(exp)
				plan(first, midBucket, nil, nil)
				exp.timeSeriesTimeBucketedSet.Apply(writtenTimeSeriesIDs(first.ts))
				second := newTestBatch(exp)
				plan(second, lastMilliOfBucket, nil, nil)
				return second
			},
			want: []wantRow{{writeNext: true}},
		},
		{
			name:    "Enabled_Reduced_RawAndReducedRowsDistinct",
			enabled: true,
			run: func(exp *clickhouseMetricsExporter) *batch {
				b := newTestBatch(exp)
				plan(b, midBucket, &reducer{}, reduced)
				plan(b, midBucket, &reducer{}, reduced)
				return b
			},
			want: []wantRow{{writeCurrent: true}, {isReduced: true, writeCurrent: true}},
		},
		{
			name:    "Enabled_Reduced_Applied_NoRow",
			enabled: true,
			run: func(exp *clickhouseMetricsExporter) *batch {
				first := newTestBatch(exp)
				plan(first, midBucket, &reducer{}, reduced)
				exp.timeSeriesTimeBucketedSet.Apply(writtenTimeSeriesIDs(first.ts))
				second := newTestBatch(exp)
				plan(second, midBucket, &reducer{}, reduced)
				return second
			},
			want: nil,
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			exp := newTimeBucketedSetExporter(t, testCase.enabled)
			b := testCase.run(exp)
			require.Len(t, b.ts, len(testCase.want))
			for i, want := range testCase.want {
				got := b.ts[i]
				assert.Equal(t, want.isReduced, got.isReduced, "row %d isReduced", i)
				assert.Equal(t, want.writeCurrent, got.writeCurrent, "row %d writeCurrent", i)
				assert.Equal(t, want.writeNext, got.writeNext, "row %d writeNext", i)
				assert.Equal(t, bucketStart, got.bucketStart, "row %d bucketStart", i)
				assert.NotEmpty(t, got.labels, "row %d labels", i)
				assert.NotEmpty(t, got.attrs, "row %d attrs", i)
			}
		})
	}
}

func Test_planTimeSeriesRuleChange(t *testing.T) {
	bucketStart := time.Date(2026, 9, 22, 10, 0, 0, 0, time.UTC).UnixMilli()

	pointAttrs := pcommon.NewMap()
	pointAttrs.PutStr("host", "a")
	point := pkgfingerprint.NewFingerprint(pkgfingerprint.PointFingerprintType, 0, pointAttrs, map[string]string{"__temporality__": "Unspecified"})

	// reducedFingerprint is 0 when no rule applies to the datapoint
	type datapoint struct {
		at                 time.Duration
		reducedFingerprint uint64
	}
	type wantRow struct {
		reducedFingerprint uint64
		isReduced          bool
		writeCurrent       bool
		writeNext          bool
		bucket             time.Duration
	}

	testCases := []struct {
		name        string
		fingerprint uint64
		// every batch but the last is sent; want is the rows of the last one
		batches [][]datapoint
		want    []wantRow
	}{
		{
			name:        "RuleUnchanged_NoRow",
			fingerprint: 41,
			batches: [][]datapoint{
				{{at: 5 * time.Minute, reducedFingerprint: 71}},
				{{at: 20 * time.Minute, reducedFingerprint: 71}},
			},
			want: nil,
		},
		{
			name:        "RuleDeleted_RawRowWithoutReducedFingerprint",
			fingerprint: 42,
			batches: [][]datapoint{
				{{at: 5 * time.Minute, reducedFingerprint: 72}},
				{{at: 20 * time.Minute}},
			},
			want: []wantRow{{writeCurrent: true}},
		},
		{
			name:        "RuleCreated_RawRowWithReducedFingerprint",
			fingerprint: 43,
			batches: [][]datapoint{
				{{at: 5 * time.Minute}},
				{{at: 20 * time.Minute, reducedFingerprint: 73}},
			},
			want: []wantRow{
				{reducedFingerprint: 73, writeCurrent: true},
				{reducedFingerprint: 73, isReduced: true, writeCurrent: true},
			},
		},
		{
			name:        "RuleEdited_RawRowWithNewReducedFingerprint",
			fingerprint: 44,
			batches: [][]datapoint{
				{{at: 5 * time.Minute, reducedFingerprint: 74}},
				{{at: 20 * time.Minute, reducedFingerprint: 84}},
			},
			want: []wantRow{
				{reducedFingerprint: 84, writeCurrent: true},
				{reducedFingerprint: 84, isReduced: true, writeCurrent: true},
			},
		},
		{
			name:        "RuleDeleted_AfterPreWrite_RawRowForNextBucket",
			fingerprint: 45,
			batches: [][]datapoint{
				{{at: 5 * time.Minute, reducedFingerprint: 75}},
				{{at: time.Hour - time.Millisecond, reducedFingerprint: 75}},
				{{at: time.Hour + time.Minute}},
			},
			want: []wantRow{{writeCurrent: true, bucket: time.Hour}},
		},
		{
			name:        "RuleCreated_InsideOneBatch_RawRowForEachReducedFingerprint",
			fingerprint: 46,
			batches: [][]datapoint{
				{{at: 19 * time.Minute}, {at: 21 * time.Minute, reducedFingerprint: 76}},
			},
			want: []wantRow{
				{writeCurrent: true},
				{reducedFingerprint: 76, writeCurrent: true},
				{reducedFingerprint: 76, isReduced: true, writeCurrent: true},
			},
		},
		{
			name:        "RuleCreated_SeriesIsItsOwnReduction_RawAndReducedRows",
			fingerprint: 47,
			batches: [][]datapoint{
				{{at: 5 * time.Minute}},
				{{at: 20 * time.Minute, reducedFingerprint: 47}},
			},
			want: []wantRow{
				{reducedFingerprint: 47, writeCurrent: true},
				{reducedFingerprint: 47, isReduced: true, writeCurrent: true},
			},
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			exp := newTimeBucketedSetExporter(t, true)
			var b *batch
			for i, datapoints := range testCase.batches {
				if i > 0 {
					exp.timeSeriesTimeBucketedSet.Apply(writtenTimeSeriesIDs(b.ts))
				}
				b = newBatch(zap.NewNop(), exp.timeSeriesTimeBucketedSet, 0, 0, 0)
				for _, dp := range datapoints {
					row := ts{metricName: "http.requests", fingerprint: testCase.fingerprint, reducedFingerprint: dp.reducedFingerprint, unixMilli: bucketStart + dp.at.Milliseconds()}
					var reduced *reducedSeries
					if dp.reducedFingerprint != 0 {
						reduced = &reducedSeries{fingerprint: dp.reducedFingerprint, point: point, scope: point, resource: point}
					}
					b.nowMilli = row.unixMilli
					b.planTimeSeries(row, point, map[string]string{"__scope.name__": "test"}, map[string]string{"service.name": "svc"}, &reducer{}, reduced)
				}
			}

			require.Len(t, b.ts, len(testCase.want))
			for i, want := range testCase.want {
				got := b.ts[i]
				assert.Equal(t, want.reducedFingerprint, got.reducedFingerprint, "row %d reducedFingerprint", i)
				assert.Equal(t, want.isReduced, got.isReduced, "row %d isReduced", i)
				assert.Equal(t, want.writeCurrent, got.writeCurrent, "row %d writeCurrent", i)
				assert.Equal(t, want.writeNext, got.writeNext, "row %d writeNext", i)
				assert.Equal(t, bucketStart+want.bucket.Milliseconds(), got.bucketStart, "row %d bucketStart", i)
			}
		})
	}
}
