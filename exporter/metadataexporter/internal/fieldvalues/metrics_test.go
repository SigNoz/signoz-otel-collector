package fieldvalues

import (
	"context"
	"encoding/json"
	"math"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/pipeline"
	"go.uber.org/zap"

	seriesfingerprint "github.com/SigNoz/signoz-otel-collector/internal/common/fingerprint"
)

// takeMetricRows returns the rows written since the last call, as sorted
// lines of metric name, context, name and value. The line of a row with no
// set, or of a field that is not in the hash of its set, says so. sets has
// the ids of the sets of each metric name.
func (w *fakeWriter) takeMetricRows() (lines []string, sets map[string]map[uint64]struct{}) {
	sets = make(map[string]map[uint64]struct{})
	for _, r := range w.rows {
		line := r.key.metricName() + " " + r.key.ctx.String() + " " + r.key.name + "=" + r.str
		switch {
		case r.key.ctx == contextResource || r.key.ctx == contextMetric:
		case r.attrsHash == 0:
			line += " (no set)"
		case r.attrsHash == overflowSet:
			line += " (overflow set)"
		case !r.inHash:
			line += " (not in the hash)"
		}
		lines = append(lines, line)
		if r.attrsHash > overflowSet {
			if sets[r.key.metricName()] == nil {
				sets[r.key.metricName()] = make(map[uint64]struct{})
			}
			sets[r.key.metricName()][r.attrsHash] = struct{}{}
		}
	}
	w.rows = nil
	sort.Strings(lines)
	return lines, sets
}

// takeMetricKeys flushes the keys of e and returns the keys written since
// the last call, as sorted lines of metric name, context and name.
func (w *fakeWriter) takeMetricKeys(e *Writer) []string {
	e.flushKeys(context.Background(), keysFlushTimeout)
	out := make([]string, 0, len(w.keys))
	for _, k := range w.keys {
		out = append(out, k.metricName()+" "+k.ctx.String()+" "+k.name+" "+k.dataType.String())
	}
	w.keys = nil
	sort.Strings(out)
	return out
}

// gaugeOf returns a gauge of one resource with a point for each map of
// attributes.
func gaugeOf(t *testing.T, resource map[string]any, name string, points ...map[string]any) pmetric.Metrics {
	t.Helper()
	md := pmetric.NewMetrics()
	rm := md.ResourceMetrics().AppendEmpty()
	require.NoError(t, rm.Resource().Attributes().FromRaw(resource))
	m := rm.ScopeMetrics().AppendEmpty().Metrics().AppendEmpty()
	m.SetName(name)
	dps := m.SetEmptyGauge().DataPoints()
	for _, attrs := range points {
		require.NoError(t, dps.AppendEmpty().Attributes().FromRaw(attrs))
	}
	return md
}

func TestSeriesHasRowsForItsResourceItsMetricAndItsLabels(t *testing.T) {
	e, w := newTestWriter(t, Settings{Signal: pipeline.SignalMetrics})
	md := gaugeOf(t, map[string]any{"service.name": "checkout", "host.name": "h1"}, "http.server.active_requests",
		map[string]any{"http.method": "GET", "http.status_code": int64(200), "ratio": 0.5, "empty": ""},
		map[string]any{"http.method": "POST", "http.status_code": int64(200), "ratio": 0.5, "empty": ""})
	sm := md.ResourceMetrics().At(0).ScopeMetrics().At(0)
	sm.Scope().SetName("otel-go")
	sm.Scope().Attributes().PutStr("lib", "otelhttp")

	e.WriteMetrics(context.Background(), md)
	rows, sets := w.takeMetricRows()
	assert.Equal(t, []string{
		" metric __name__=http.server.active_requests",
		" resource host.name=h1",
		" resource service.name=checkout",
		"http.server.active_requests attribute http.method=GET",
		"http.server.active_requests attribute http.method=POST",
		"http.server.active_requests attribute http.status_code=200",
		"http.server.active_requests attribute http.status_code=200",
		"http.server.active_requests attribute ratio=0.5",
		"http.server.active_requests attribute ratio=0.5",
		"http.server.active_requests resource host.name=h1",
		"http.server.active_requests resource service.name=checkout",
		"http.server.active_requests scope lib=otelhttp",
		"http.server.active_requests scope lib=otelhttp",
	}, rows, "the rows of the resource have no metric name; the metric has a row for each value of a resource attribute; each series has a row for each label with a value; the name of the scope is not a label")
	assert.Len(t, sets["http.server.active_requests"], 2, "each series is a set")
	assert.Equal(t, []string{
		"http.server.active_requests attribute empty string",
		"http.server.active_requests attribute http.method string",
		"http.server.active_requests attribute http.status_code string",
		"http.server.active_requests attribute ratio string",
		"http.server.active_requests resource host.name string",
		"http.server.active_requests resource service.name string",
		"http.server.active_requests scope lib string",
	}, w.takeMetricKeys(e), "the keys of a metric are the attributes of its resource and its labels, all strings")

	e.WriteMetrics(context.Background(), md)
	rows, _ = w.takeMetricRows()
	assert.Empty(t, rows, "the resource, the metric and the series have their rows of the window")
	assert.Empty(t, w.takeMetricKeys(e))
}

func TestSeriesOfAPointHaveTheStoredNames(t *testing.T) {
	testCases := []struct {
		name     string
		metric   func(pmetric.Metric)
		wantRows []string
		wantKeys []string
	}{
		{
			name: "Sum_WithNoLabels",
			metric: func(m pmetric.Metric) {
				m.SetEmptySum().DataPoints().AppendEmpty()
			},
			wantRows: []string{" metric __name__=m", "m resource service.name=checkout"},
			wantKeys: []string{"m resource service.name string"},
		},
		{
			name: "Gauge_WithAttributesNamedAsTheLabelsOfBucketsAndQuantiles",
			metric: func(m pmetric.Metric) {
				dps := m.SetEmptyGauge().DataPoints()
				for _, bound := range []string{"0.5", "10"} {
					dp := dps.AppendEmpty()
					dp.Attributes().PutStr("route", "/cart")
					dp.Attributes().PutStr("le", bound)
					dp.Attributes().PutStr("quantile", bound)
				}
			},
			wantRows: []string{
				" metric __name__=m",
				"m attribute le=0.5",
				"m attribute le=10",
				"m attribute quantile=0.5",
				"m attribute quantile=10",
				"m attribute route=/cart",
				"m attribute route=/cart",
				"m resource service.name=checkout",
			},
			wantKeys: []string{
				"m attribute le string",
				"m attribute quantile string",
				"m attribute route string",
				"m resource service.name string",
			},
		},
		{
			name: "Histogram_WithAnAttributeNamedAsTheLabelOfItsBuckets",
			metric: func(m pmetric.Metric) {
				dp := m.SetEmptyHistogram().DataPoints().AppendEmpty()
				dp.Attributes().PutStr("le", "low")
				dp.ExplicitBounds().FromRaw([]float64{0.5, 10})
			},
			wantRows: []string{
				" metric __name__=m.bucket",
				" metric __name__=m.count",
				"m.bucket resource service.name=checkout",
				"m.count attribute le=low",
				"m.count resource service.name=checkout",
			},
			wantKeys: []string{
				"m.bucket resource service.name string",
				"m.count attribute le string",
				"m.count resource service.name string",
			},
		},
		{
			name: "Histogram_WithSum",
			metric: func(m pmetric.Metric) {
				dp := m.SetEmptyHistogram().DataPoints().AppendEmpty()
				dp.Attributes().PutStr("route", "/cart")
				dp.SetSum(3)
				dp.ExplicitBounds().FromRaw([]float64{0.5, 10})
			},
			wantRows: []string{
				" metric __name__=m.bucket",
				" metric __name__=m.count",
				" metric __name__=m.sum",
				"m.bucket attribute route=/cart",
				"m.bucket resource service.name=checkout",
				"m.count attribute route=/cart",
				"m.count resource service.name=checkout",
				"m.sum attribute route=/cart",
				"m.sum resource service.name=checkout",
			},
			wantKeys: []string{
				"m.bucket attribute route string",
				"m.bucket resource service.name string",
				"m.count attribute route string",
				"m.count resource service.name string",
				"m.sum attribute route string",
				"m.sum resource service.name string",
			},
		},
		{
			name: "Histogram_WithNoLabels",
			metric: func(m pmetric.Metric) {
				m.SetEmptyHistogram().DataPoints().AppendEmpty().ExplicitBounds().FromRaw([]float64{0.5, 10})
			},
			wantRows: []string{
				" metric __name__=m.bucket",
				" metric __name__=m.count",
				"m.bucket resource service.name=checkout",
				"m.count resource service.name=checkout",
			},
			wantKeys: []string{
				"m.bucket resource service.name string",
				"m.count resource service.name string",
			},
		},
		{
			name: "ExponentialHistogram_WithMinAndMax",
			metric: func(m pmetric.Metric) {
				m.SetEmptyExponentialHistogram().SetAggregationTemporality(pmetric.AggregationTemporalityDelta)
				dp := m.ExponentialHistogram().DataPoints().AppendEmpty()
				dp.SetMin(1)
				dp.SetMax(2)
			},
			wantRows: []string{
				" metric __name__=m.count",
				" metric __name__=m.max",
				" metric __name__=m.min",
				"m.count resource service.name=checkout",
				"m.max resource service.name=checkout",
				"m.min resource service.name=checkout",
			},
			wantKeys: []string{
				"m.count resource service.name string",
				"m.max resource service.name string",
				"m.min resource service.name string",
			},
		},
		{
			name: "Summary_WithQuantiles",
			metric: func(m pmetric.Metric) {
				dp := m.SetEmptySummary().DataPoints().AppendEmpty()
				dp.Attributes().PutStr("route", "/cart")
				dp.QuantileValues().AppendEmpty().SetQuantile(0.5)
				dp.QuantileValues().AppendEmpty().SetQuantile(0.99)
			},
			wantRows: []string{
				" metric __name__=m.count",
				" metric __name__=m.quantile",
				" metric __name__=m.sum",
				"m.count attribute route=/cart",
				"m.count resource service.name=checkout",
				"m.quantile attribute quantile=0.5 (no set)",
				"m.quantile attribute quantile=0.99 (no set)",
				"m.quantile attribute route=/cart",
				"m.quantile resource service.name=checkout",
				"m.sum attribute route=/cart",
				"m.sum resource service.name=checkout",
			},
			wantKeys: []string{
				"m.count attribute route string",
				"m.count resource service.name string",
				"m.quantile attribute quantile string",
				"m.quantile attribute route string",
				"m.quantile resource service.name string",
				"m.sum attribute route string",
				"m.sum resource service.name string",
			},
		},
		{
			name: "Summary_WithNoQuantiles",
			metric: func(m pmetric.Metric) {
				m.SetEmptySummary().DataPoints().AppendEmpty()
			},
			wantRows: []string{
				" metric __name__=m.count",
				" metric __name__=m.sum",
				"m.count resource service.name=checkout",
				"m.sum resource service.name=checkout",
			},
			wantKeys: []string{
				"m.count resource service.name string",
				"m.sum resource service.name string",
			},
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			e, w := newTestWriter(t, Settings{Signal: pipeline.SignalMetrics})
			md := pmetric.NewMetrics()
			rm := md.ResourceMetrics().AppendEmpty()
			rm.Resource().Attributes().PutStr("service.name", "checkout")
			m := rm.ScopeMetrics().AppendEmpty().Metrics().AppendEmpty()
			m.SetName("m")
			testCase.metric(m)

			e.WriteMetrics(context.Background(), md)
			rows, _ := w.takeMetricRows()
			assert.ElementsMatch(t, append([]string{" resource service.name=checkout"}, testCase.wantRows...), rows)
			assert.Equal(t, testCase.wantKeys, w.takeMetricKeys(e))

			e.WriteMetrics(context.Background(), md)
			rows, _ = w.takeMetricRows()
			assert.Empty(t, rows, "each row is written one time in the window")
		})
	}
}

// A quantile is a value of the metric and not of a series: two pods with
// the same quantiles give one row for each quantile.
func TestQuantileOfASummaryHasOneRowForItsMetric(t *testing.T) {
	e, w := newTestWriter(t, Settings{Signal: pipeline.SignalMetrics})
	for _, pod := range []string{"p1", "p2"} {
		md := pmetric.NewMetrics()
		rm := md.ResourceMetrics().AppendEmpty()
		rm.Resource().Attributes().PutStr("k8s.pod.name", pod)
		m := rm.ScopeMetrics().AppendEmpty().Metrics().AppendEmpty()
		m.SetName("rpc.duration")
		dp := m.SetEmptySummary().DataPoints().AppendEmpty()
		dp.QuantileValues().AppendEmpty().SetQuantile(0.5)
		dp.QuantileValues().AppendEmpty().SetQuantile(0.99)
		e.WriteMetrics(context.Background(), md)
	}
	var first uint64
	var quantiles []string
	for _, r := range w.rows {
		if r.key.name == "k8s.pod.name" && r.str == "p1" && r.key.metricName() == "" {
			first = r.resourceHash
		}
		if r.key.name == "quantile" {
			quantiles = append(quantiles, r.key.metricName()+" "+r.key.ctx.String()+" "+r.str)
			assert.Equal(t, first, r.resourceHash, "the row has the resource that had the quantile first")
			assert.False(t, r.inHash)
		}
	}
	assert.Equal(t, []string{"rpc.duration.quantile attribute 0.5", "rpc.duration.quantile attribute 0.99"}, quantiles)
}

// A push whose insert of values fails gives the row of the day again at
// its next try. The row waits one time for its insert.
func TestRowOfTheDayOfAResourceAttributeOfAMetricWaitsOneTimeAfterFailedInserts(t *testing.T) {
	e, w := newTestWriter(t, Settings{Signal: pipeline.SignalMetrics})
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	e.now = func() time.Time { return now }
	w.inDatabase = []fieldKey{{ctx: contextResource, dataType: typeString, name: "k8s.pod.uid"}}
	e.readOverLimit(context.Background(), keysFlushTimeout, false)
	w.failRows = 3
	for range 3 {
		e.WriteMetrics(context.Background(), gaugeOf(t, map[string]any{"service.name": "checkout", "k8s.pod.uid": "u1"}, "jobs.active", map[string]any{}))
		now = now.Add(keysFlushInterval)
	}
	require.Zero(t, w.failRows, "each push made an insert")
	assert.Equal(t, []overField{{key: fieldKey{ctx: contextResource, dataType: typeString, name: "k8s.pod.uid", metric: "jobs.active"}, day: utcDay(now)}}, w.overLimitOf(e))
}

// The metrics exporter sets le on a bucket series and quantile on a
// quantile series, in place of an attribute of the point with that name. An
// attribute of the scope or of the resource takes the place of that label.
func TestLabelThatTheMetricsExporterSetsIsTheStoredOne(t *testing.T) {
	testCases := []struct {
		name  string
		label string
		// part has the attribute with the name of the label.
		part string
		// wantRows is false for the label that has no rows here.
		wantRows bool
	}{
		{name: "Bucket_AttributeOfThePoint", label: "le", part: "point"},
		{name: "Bucket_AttributeOfTheScope", label: "le", part: "scope", wantRows: true},
		{name: "Bucket_AttributeOfTheResource", label: "le", part: "resource", wantRows: true},
		{name: "Bucket_NoAttribute", label: "le"},
		{name: "Quantile_AttributeOfThePoint", label: "quantile", part: "point", wantRows: true},
		{name: "Quantile_AttributeOfTheScope", label: "quantile", part: "scope", wantRows: true},
		{name: "Quantile_AttributeOfTheResource", label: "quantile", part: "resource", wantRows: true},
		{name: "Quantile_NoAttribute", label: "quantile", wantRows: true},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			label := testCase.label
			attrs := func(part string) map[string]any {
				if part == testCase.part {
					return map[string]any{label: "of the " + part, "route": "/cart"}
				}
				return map[string]any{}
			}
			md := pmetric.NewMetrics()
			rm := md.ResourceMetrics().AppendEmpty()
			require.NoError(t, rm.Resource().Attributes().FromRaw(attrs("resource")))
			sm := rm.ScopeMetrics().AppendEmpty()
			require.NoError(t, sm.Scope().Attributes().FromRaw(attrs("scope")))
			m := sm.Metrics().AppendEmpty()
			m.SetName("m")
			var point pcommon.Map
			series := "m.bucket"
			if label == "le" {
				dp := m.SetEmptyHistogram().DataPoints().AppendEmpty()
				dp.ExplicitBounds().FromRaw([]float64{0.5})
				point = dp.Attributes()
			} else {
				dp := m.SetEmptySummary().DataPoints().AppendEmpty()
				dp.QuantileValues().AppendEmpty().SetQuantile(0.5)
				point = dp.Attributes()
				series = "m.quantile"
			}
			require.NoError(t, point.FromRaw(attrs("point")))

			// The labels of the series, as the metrics exporter makes
			// them.
			resource := seriesfingerprint.NewFingerprint(seriesfingerprint.ResourceFingerprintType, seriesfingerprint.InitialOffset, rm.Resource().Attributes(), map[string]string{})
			scope := seriesfingerprint.NewFingerprint(seriesfingerprint.ScopeFingerprintType, resource.Hash(), sm.Scope().Attributes(), map[string]string{})
			fingerprint := seriesfingerprint.NewFingerprint(seriesfingerprint.PointFingerprintType, scope.Hash(), point, map[string]string{label: "0.5"})
			var stored map[string]string
			require.NoError(t, json.Unmarshal([]byte(seriesfingerprint.NewLabelsAsJSONString(series, fingerprint.AttributesAsMap(), scope.AttributesAsMap(), resource.AttributesAsMap())), &stored))

			e, w := newTestWriter(t, Settings{Signal: pipeline.SignalMetrics})
			e.WriteMetrics(context.Background(), md)
			var got []string
			for _, r := range w.rows {
				if r.key.name == label && (r.key.metricName() == series || r.key.metricName() == "") {
					got = append(got, r.str)
				}
			}
			keys := 0
			for _, k := range w.takeMetricKeys(e) {
				fields := strings.Fields(k)
				require.Len(t, fields, 4)
				if fields[0] == series && fields[2] == label {
					keys++
				}
			}
			if !testCase.wantRows {
				assert.Empty(t, got)
				assert.Zero(t, keys)
				return
			}
			assert.NotEmpty(t, got)
			for _, v := range got {
				assert.Equal(t, stored[label], v)
			}
			assert.Equal(t, 1, keys, "the key has one context")
		})
	}
}

func TestLabelOverItsLimitLeavesTheSetsOfItsMetricOnly(t *testing.T) {
	e, w := newTestWriter(t, Settings{Signal: pipeline.SignalMetrics})
	e.records.limit = 2
	noon := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	e.now = func() time.Time { return noon }
	resource := map[string]any{"service.name": "checkout"}
	for _, id := range []string{"1", "2", "3", "4"} {
		e.WriteMetrics(context.Background(), gaugeOf(t, resource, "jobs.active", map[string]any{"job.id": id, "queue": "mail"}))
	}
	e.WriteMetrics(context.Background(), gaugeOf(t, resource, "jobs.done", map[string]any{"job.id": "1", "queue": "mail"}))

	rows, sets := w.takeMetricRows()
	assert.Equal(t, []string{
		" metric __name__=jobs.active",
		" metric __name__=jobs.done",
		" resource service.name=checkout",
		"jobs.active attribute job.id=1",
		"jobs.active attribute job.id=2",
		"jobs.active attribute job.id=3 (not in the hash)",
		"jobs.active attribute job.id=4 (not in the hash)",
		"jobs.active attribute queue=mail",
		"jobs.active attribute queue=mail",
		"jobs.active attribute queue=mail",
		"jobs.active resource service.name=checkout",
		"jobs.done attribute job.id=1",
		"jobs.done attribute queue=mail",
		"jobs.done resource service.name=checkout",
	}, rows, "the third value of job.id of jobs.active is over the limit of 2; the label of jobs.done has its own count")
	assert.Len(t, sets["jobs.active"], 3, "two sets with job.id, and one of the series without it")

	e.writeOverLimit(context.Background(), keysFlushTimeout)
	assert.Equal(t, []overField{{key: fieldKey{ctx: contextAttribute, dataType: typeString, name: "job.id", metric: "jobs.active"}, day: utcDay(noon)}}, w.overLimit)
}

// A label that is out of the hash has a row for each of its values, up to
// the count of the sample of a day.
func TestLabelOutOfTheHashHasASampleOfItsValues(t *testing.T) {
	e, w := newTestWriter(t, Settings{Signal: pipeline.SignalMetrics})
	e.records.limit, e.records.sample = 2, 4
	for id := 1; id <= 9; id++ {
		e.WriteMetrics(context.Background(), gaugeOf(t, map[string]any{"service.name": "checkout"}, "jobs.active", map[string]any{"job.id": strconv.Itoa(id), "queue": "mail"}))
	}
	rows, _ := w.takeMetricRows()
	assert.Equal(t, []string{
		" metric __name__=jobs.active",
		" resource service.name=checkout",
		"jobs.active attribute job.id=1",
		"jobs.active attribute job.id=2",
		"jobs.active attribute job.id=3 (not in the hash)",
		"jobs.active attribute job.id=4 (not in the hash)",
		"jobs.active attribute job.id=5 (not in the hash)",
		"jobs.active attribute job.id=6 (not in the hash)",
		"jobs.active attribute job.id=7 (not in the hash)",
		"jobs.active attribute queue=mail",
		"jobs.active attribute queue=mail",
		"jobs.active attribute queue=mail",
		"jobs.active resource service.name=checkout",
	}, rows, "the third value takes job.id out of the hash; the sample has one value more than its count of 4")
}

// The row of the day of a label is written when the label leaves the hash,
// long before its sample is full. So a collector that starts keeps the
// sample of a label with a row of the day.
func TestLabelWithARowOfTheDayKeepsItsSampleAfterAStart(t *testing.T) {
	e, w := newTestWriter(t, Settings{Signal: pipeline.SignalMetrics})
	noon := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	e.now = func() time.Time { return noon }
	w.inDatabase = []fieldKey{{ctx: contextAttribute, dataType: typeString, name: "job.id", metric: "jobs.active"}}
	w.inDatabaseDay = utcDay(noon)
	e.readOverLimit(context.Background(), overLimitStartTimeout, true)

	e.WriteMetrics(context.Background(), gaugeOf(t, map[string]any{"service.name": "checkout"}, "jobs.active",
		map[string]any{"job.id": "1"}, map[string]any{"job.id": "2"}))
	rows, _ := w.takeMetricRows()
	assert.Equal(t, []string{
		" metric __name__=jobs.active",
		" resource service.name=checkout",
		"jobs.active attribute job.id=1 (not in the hash)",
		"jobs.active attribute job.id=2 (not in the hash)",
		"jobs.active resource service.name=checkout",
	}, rows)
}

// The metrics exporter stores a label with a line break. The store of
// values does not: see isStoredValue.
func TestLabelAndResourceValueWithALineBreakHaveNoRow(t *testing.T) {
	e, w := newTestWriter(t, Settings{Signal: pipeline.SignalMetrics})
	e.WriteMetrics(context.Background(), gaugeOf(t,
		map[string]any{"service.name": "checkout", "host.banner": "line 1\nline 2"},
		"jobs.active", map[string]any{"queue": "mail", "note": "a\nb"}))
	rows, _ := w.takeMetricRows()
	assert.Equal(t, []string{
		" metric __name__=jobs.active",
		" resource service.name=checkout",
		"jobs.active attribute queue=mail",
		"jobs.active resource service.name=checkout",
	}, rows)
	assert.Equal(t, []string{
		"jobs.active attribute note string",
		"jobs.active attribute queue string",
		"jobs.active resource host.banner string",
		"jobs.active resource service.name string",
	}, w.takeMetricKeys(e))
}

func TestLabelWithARowIsOutFromTheFirstPush(t *testing.T) {
	e, w := newTestWriter(t, Settings{Signal: pipeline.SignalMetrics})
	w.inDatabase = []fieldKey{{ctx: contextAttribute, dataType: typeString, name: "job.id", metric: "jobs.active.count"}}
	e.readOverLimit(context.Background(), keysFlushTimeout, false)

	md := pmetric.NewMetrics()
	rm := md.ResourceMetrics().AppendEmpty()
	rm.Resource().Attributes().PutStr("service.name", "checkout")
	m := rm.ScopeMetrics().AppendEmpty().Metrics().AppendEmpty()
	m.SetName("jobs.active")
	m.SetEmptyExponentialHistogram().SetAggregationTemporality(pmetric.AggregationTemporalityDelta)
	m.ExponentialHistogram().DataPoints().AppendEmpty().Attributes().PutStr("job.id", "1")
	e.WriteMetrics(context.Background(), md)
	other := gaugeOf(t, map[string]any{"service.name": "checkout"}, "jobs.active", map[string]any{"job.id": "1"})
	e.WriteMetrics(context.Background(), other)

	rows, _ := w.takeMetricRows()
	assert.Equal(t, []string{
		" metric __name__=jobs.active",
		" metric __name__=jobs.active.count",
		" resource service.name=checkout",
		"jobs.active attribute job.id=1",
		"jobs.active resource service.name=checkout",
		"jobs.active.count attribute job.id=1 (not in the hash)",
		"jobs.active.count resource service.name=checkout",
	}, rows, "the row is of the stored name of the series: the gauge with the name of the histogram has its own count")
}

// podsOf returns one push for each pod, of a gauge with no labels.
func podsOf(t *testing.T, metric string, pods ...string) []pmetric.Metrics {
	t.Helper()
	out := make([]pmetric.Metrics, 0, len(pods))
	for _, pod := range pods {
		out = append(out, gaugeOf(t, map[string]any{"service.name": "checkout", "k8s.pod.name": pod}, metric, map[string]any{}))
	}
	return out
}

func TestValueOfAResourceAttributeHasOneRowForEachMetric(t *testing.T) {
	e, w := newTestWriter(t, Settings{Signal: pipeline.SignalMetrics})
	for _, md := range append(podsOf(t, "jobs.active", "p1", "p2"), podsOf(t, "jobs.done", "p2")...) {
		e.WriteMetrics(context.Background(), md)
	}
	var first uint64
	for _, r := range w.rows {
		if r.key.name == "k8s.pod.name" && r.str == "p1" && r.key.metricName() == "" {
			first = r.resourceHash
		}
	}
	require.NotZero(t, first)
	for _, r := range w.rows {
		if r.key.metricName() == "jobs.active" && r.key.name == "service.name" {
			assert.Equal(t, first, r.resourceHash, "the row has the resource that had the value first")
			assert.Zero(t, r.attrsHash)
			assert.False(t, r.inHash, "a read with a filter on a resource does not use the row")
		}
	}
	rows, _ := w.takeMetricRows()
	assert.Equal(t, []string{
		" metric __name__=jobs.active",
		" metric __name__=jobs.active",
		" metric __name__=jobs.done",
		" resource k8s.pod.name=p1",
		" resource k8s.pod.name=p2",
		" resource service.name=checkout",
		" resource service.name=checkout",
		"jobs.active resource k8s.pod.name=p1",
		"jobs.active resource k8s.pod.name=p2",
		"jobs.active resource service.name=checkout",
		"jobs.done resource k8s.pod.name=p2",
		"jobs.done resource service.name=checkout",
	}, rows, "the two pods of jobs.active have one row of the service for the metric")
}

// overLimitOf inserts the fields that passed their limit and returns them.
func (w *fakeWriter) overLimitOf(e *Writer) []overField {
	e.writeOverLimit(context.Background(), keysFlushTimeout)
	over := w.overLimit
	w.overLimit = nil
	return over
}

// A new value of an attribute that is out of the id of a resource makes no
// new resource. Only a new resource of a metric writes the rows with the
// name of the metric, so those rows would not have the value.
func TestResourceAttributeOutOfTheIDHasNoRowsWithTheMetric(t *testing.T) {
	e, w := newTestWriter(t, Settings{Signal: pipeline.SignalMetrics})
	noon := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	e.now = func() time.Time { return noon }
	w.inDatabase = []fieldKey{{ctx: contextResource, dataType: typeString, name: "k8s.pod.uid"}}
	e.readOverLimit(context.Background(), keysFlushTimeout, false)
	for _, service := range []string{"checkout", "cart"} {
		for _, uid := range []string{"u1", "u2", "u3"} {
			e.WriteMetrics(context.Background(), gaugeOf(t, map[string]any{"service.name": service, "k8s.pod.uid": service + "-" + uid}, "jobs.active", map[string]any{}))
		}
	}
	var rows []string
	for _, r := range w.rows {
		if r.key.metricName() == "jobs.active" {
			rows = append(rows, r.key.name+"="+r.str)
		}
	}
	assert.ElementsMatch(t, []string{"service.name=checkout", "service.name=cart"}, rows)
	assert.Equal(t, []overField{{key: fieldKey{ctx: contextResource, dataType: typeString, name: "k8s.pod.uid", metric: "jobs.active"}, day: utcDay(noon)}},
		w.overLimitOf(e), "one row for the day, and not one for each resource")
}

// For a metric and a resource attribute, a reader must find each value in
// the rows with the name of the metric, or a row of the day in
// field_days_over_limit.
func TestResourceAttributeOverItsLimitHasTheRowOfEachDayForAMetric(t *testing.T) {
	e, w := newTestWriter(t, Settings{Signal: pipeline.SignalMetrics})
	e.fields.limit = 2
	noon := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	now := noon
	e.now = func() time.Time { return now }
	pod := fieldKey{ctx: contextResource, dataType: typeString, name: "k8s.pod.name"}
	podOfMetric := fieldKey{ctx: contextResource, dataType: typeString, name: "k8s.pod.name", metric: "jobs.active"}
	push := func(pods ...string) (rows []string, over []overField) {
		for _, md := range podsOf(t, "jobs.active", pods...) {
			e.WriteMetrics(context.Background(), md)
		}
		for _, r := range w.rows {
			if r.key.metricName() == "jobs.active" {
				rows = append(rows, r.key.name+"="+r.str)
			}
		}
		w.rows = nil
		return rows, w.overLimitOf(e)
	}

	rows, over := push("p1", "p2")
	assert.ElementsMatch(t, []string{"service.name=checkout", "k8s.pod.name=p1", "k8s.pod.name=p2"}, rows, "each value has its row")
	assert.Empty(t, over)

	rows, over = push("p3", "p4")
	assert.Empty(t, rows, "the third pod takes the attribute out of the id; the pods are then one resource, so the fourth one would not be seen")
	assert.ElementsMatch(t, []overField{{key: pod, day: utcDay(noon)}, {key: podOfMetric, day: utcDay(noon)}}, over,
		"the row with no metric name takes the attribute out of the id; the row with the metric name is for the reader")

	rows, over = push("p4")
	assert.Empty(t, rows)
	assert.Empty(t, over, "the day has its row")

	// In the last hour of a day, the next day has its row before its
	// first push.
	now = noon.Add(12*time.Hour - time.Millisecond)
	rows, over = push("p4")
	assert.Equal(t, []string{"service.name=checkout"}, rows, "the rows of the next day are written ahead")
	assert.Equal(t, []overField{{key: podOfMetric, day: utcDay(noon) + 1}}, over)

	now = noon.Add(24 * time.Hour)
	rows, over = push("p5")
	assert.Empty(t, rows)
	assert.Empty(t, over, "the day has its row")

	now = noon.Add(48 * time.Hour)
	rows, over = push("p5")
	assert.Equal(t, []string{"service.name=checkout"}, rows)
	assert.Equal(t, []overField{{key: podOfMetric, day: utcDay(noon) + 2}}, over, "a day with no push in the last hour of the day before has the row with its first push")
}

// One push can need an id for the day and for the next day: the row of the
// day is new, and the resource is written ahead for the metric.
func TestRowOfTheDayAndOfTheNextDayAreOfOnePush(t *testing.T) {
	e, w := newTestWriter(t, Settings{Signal: pipeline.SignalMetrics})
	noon := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	now := noon
	e.now = func() time.Time { return now }
	// Without the uid, each pod of the service has the id of this resource.
	e.WriteMetrics(context.Background(), gaugeOf(t, map[string]any{"service.name": "checkout"}, "jobs.active", map[string]any{}))
	w.inDatabase = []fieldKey{{ctx: contextResource, dataType: typeString, name: "k8s.pod.uid"}}
	e.readOverLimit(context.Background(), keysFlushTimeout, false)
	uidOfMetric := fieldKey{ctx: contextResource, dataType: typeString, name: "k8s.pod.uid", metric: "jobs.active"}
	md := gaugeOf(t, map[string]any{"service.name": "checkout", "k8s.pod.uid": "u1"}, "jobs.active", map[string]any{})

	now = noon.Add(12*time.Hour - time.Millisecond)
	e.WriteMetrics(context.Background(), md)
	assert.ElementsMatch(t, []overField{{key: uidOfMetric, day: utcDay(noon)}, {key: uidOfMetric, day: utcDay(noon) + 1}}, w.overLimitOf(e))

	e.WriteMetrics(context.Background(), md)
	assert.Empty(t, w.overLimitOf(e), "the two ids are in the set of ids")
}

// Without an attribute that is out of the id, a resource can have the id of
// a resource that the metric has from an earlier push. The row of the day
// must not wait for a resource that is new for the metric.
func TestResourceAttributeOutOfTheIDHasTheRowOfTheDayForAResourceThatTheMetricHas(t *testing.T) {
	e, w := newTestWriter(t, Settings{Signal: pipeline.SignalMetrics})
	e.fields.limit = 2
	noon := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	now := noon
	e.now = func() time.Time { return now }
	uidOfMetric := fieldKey{ctx: contextResource, dataType: typeString, name: "k8s.pod.uid", metric: "jobs.active"}
	push := func(uids ...string) (rows []string, over []overField) {
		for _, uid := range uids {
			attrs := map[string]any{"service.name": "checkout"}
			if uid != "" {
				attrs["k8s.pod.uid"] = uid
			}
			e.WriteMetrics(context.Background(), gaugeOf(t, attrs, "jobs.active", map[string]any{}))
		}
		for _, r := range w.rows {
			if r.key.metricName() == "jobs.active" && r.key.name == "k8s.pod.uid" {
				rows = append(rows, r.str)
			}
		}
		w.rows = nil
		for _, f := range w.overLimitOf(e) {
			if f.key.metric != "" {
				over = append(over, f)
			}
		}
		return rows, over
	}

	// The first resource has no uid. With the uid out of the id, each pod
	// has the id of that resource.
	rows, over := push("", "u1", "u2", "u3", "u4")
	assert.Equal(t, []string{"u1", "u2"}, rows)
	assert.Equal(t, []overField{{key: uidOfMetric, day: utcDay(noon)}}, over)

	now = noon.Add(24 * time.Hour)
	rows, over = push("", "u5", "u6")
	assert.Empty(t, rows)
	assert.Equal(t, []overField{{key: uidOfMetric, day: utcDay(noon) + 1}}, over)
}

// A row of a resource attribute with a metric name in field_days_over_limit
// is for a reader of the values of the attribute for that metric. It must
// not take the attribute out of the id of a resource.
func TestRowOfAResourceAttributeForAMetricKeepsTheAttributeInTheIDOfAResource(t *testing.T) {
	e, w := newTestWriter(t, Settings{Signal: pipeline.SignalMetrics})
	w.inDatabase = []fieldKey{{ctx: contextResource, dataType: typeString, name: "k8s.pod.name", metric: "jobs.active"}}
	e.readOverLimit(context.Background(), keysFlushTimeout, false)
	for _, md := range podsOf(t, "jobs.active", "p1", "p2") {
		e.WriteMetrics(context.Background(), md)
	}
	resources := make(map[uint64]struct{})
	for _, r := range w.rows {
		if r.key.name == "k8s.pod.name" && r.key.metricName() == "" {
			assert.True(t, r.inHash)
			resources[r.resourceHash] = struct{}{}
		}
	}
	assert.Len(t, resources, 2, "each pod is a resource")
	rows, _ := w.takeMetricRows()
	assert.Equal(t, []string{
		" metric __name__=jobs.active",
		" metric __name__=jobs.active",
		" resource k8s.pod.name=p1",
		" resource k8s.pod.name=p2",
		" resource service.name=checkout",
		" resource service.name=checkout",
		"jobs.active resource k8s.pod.name=p1",
		"jobs.active resource k8s.pod.name=p2",
		"jobs.active resource service.name=checkout",
	}, rows)
}

// The metrics exporter stores the name of the metric under the name of
// metricNameField, so a filter does not read a resource attribute with it.
func TestResourceAttributeWithTheNameOfTheMetricFieldHasNoKeyAndNoRow(t *testing.T) {
	e, w := newTestWriter(t, Settings{Signal: pipeline.SignalMetrics})
	e.WriteMetrics(context.Background(), gaugeOf(t, map[string]any{"service.name": "checkout", metricNameField: "other"}, "jobs.active", map[string]any{}))
	rows, _ := w.takeMetricRows()
	assert.Equal(t, []string{
		" metric __name__=jobs.active",
		" resource service.name=checkout",
		"jobs.active resource service.name=checkout",
	}, rows)
	assert.Equal(t, []string{"jobs.active resource service.name string"}, w.takeMetricKeys(e))
}

func TestLimitOfSetsIsForEachMetricOfAResource(t *testing.T) {
	e, w := newTestWriter(t, Settings{Signal: pipeline.SignalMetrics})
	e.maxSets = 2
	resource := map[string]any{"service.name": "checkout"}
	e.WriteMetrics(context.Background(), gaugeOf(t, resource, "queue.size",
		map[string]any{"queue": "a"}, map[string]any{"queue": "b"}, map[string]any{"queue": "c"}))
	e.WriteMetrics(context.Background(), gaugeOf(t, resource, "queue.age", map[string]any{"queue": "a"}))

	rows, _ := w.takeMetricRows()
	assert.Equal(t, []string{
		" metric __name__=queue.age",
		" metric __name__=queue.size",
		" resource service.name=checkout",
		"queue.age attribute queue=a",
		"queue.age resource service.name=checkout",
		"queue.size attribute queue=a",
		"queue.size attribute queue=b",
		"queue.size attribute queue=c (overflow set)",
		"queue.size resource service.name=checkout",
	}, rows, "the third series of queue.size has no room; queue.age of the same resource has its own count")
}

func TestSeriesWithNoRoomInTheSetOfIDsIsLeftOut(t *testing.T) {
	e, w := newTestWriter(t, Settings{Signal: pipeline.SignalMetrics})
	require.Positive(t, e.maxIDs)
	// The resource, the metric of the resource, the value of the resource
	// attribute for the metric and two series.
	e.maxIDs = 5
	noon := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	e.now = func() time.Time { return noon }
	points := []map[string]any{{"queue": "a"}, {"queue": "b"}, {"queue": "c"}, {"queue": "d"}}
	md := gaugeOf(t, map[string]any{"service.name": "checkout"}, "queue.size", points...)

	e.WriteMetrics(context.Background(), md)
	rows, _ := w.takeMetricRows()
	assert.Equal(t, []string{
		" metric __name__=queue.size",
		" resource service.name=checkout",
		"queue.size attribute queue=a",
		"queue.size attribute queue=b",
		"queue.size resource service.name=checkout",
	}, rows)

	e.WriteMetrics(context.Background(), md)
	rows, _ = w.takeMetricRows()
	assert.Empty(t, rows, "a series with no room is not written, and no id is written a second time")

	e.WriteMetrics(context.Background(), gaugeOf(t, map[string]any{"service.name": "cart"}, "queue.size", points[0]))
	rows, _ = w.takeMetricRows()
	assert.Equal(t, []string{
		" resource service.name=cart",
	}, rows, "a resource that is new is written; its metric and its series have no room")

	e.now = func() time.Time { return noon.Add(12 * time.Hour) }
	e.WriteMetrics(context.Background(), md)
	rows, _ = w.takeMetricRows()
	assert.Len(t, rows, 5, "the next day has its own room")
}

func TestValueOfALabelOverItsLimitWithNoRoomIsLeftOut(t *testing.T) {
	e, w := newTestWriter(t, Settings{Signal: pipeline.SignalMetrics})
	e.records.limit = 1
	// The resource, its metric, the value of the resource attribute for the
	// metric, the set with job.id, the set without it, and one value of
	// job.id outside the sets.
	e.maxIDs = 6
	for _, id := range []string{"1", "2", "3"} {
		e.WriteMetrics(context.Background(), gaugeOf(t, map[string]any{"service.name": "checkout"}, "jobs.active", map[string]any{"job.id": id, "queue": "mail"}))
	}
	rows, _ := w.takeMetricRows()
	assert.Equal(t, []string{
		" metric __name__=jobs.active",
		" resource service.name=checkout",
		"jobs.active attribute job.id=1",
		"jobs.active attribute job.id=2 (not in the hash)",
		"jobs.active attribute queue=mail",
		"jobs.active attribute queue=mail",
		"jobs.active resource service.name=checkout",
	}, rows, "the third value of job.id has no room")
}

// Two pushes can have the same new series in an insert at the same time.
// Each of its ids must take one place of the room of the day.
func TestIDOfTwoInsertsAtTheSameTimeIsCountedOneTime(t *testing.T) {
	e, w := newTestWriter(t, Settings{Signal: pipeline.SignalMetrics})
	noon := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	e.now = func() time.Time { return noon }
	md := gaugeOf(t, map[string]any{"service.name": "checkout"}, "queue.size", map[string]any{"queue": "a"})
	w.duringRows = func() { e.WriteMetrics(context.Background(), md) }
	e.WriteMetrics(context.Background(), md)
	require.Equal(t, 2, w.valueInserts)
	e.idsMu.Lock()
	defer e.idsMu.Unlock()
	assert.Equal(t, map[int64]int{e.ids.BucketStart(noon.UnixMilli()): 4}, e.idsIn, "the resource, its metric, the service of the metric and the series")
}

func TestSetOfIDsOfMetricsHasTheSizeOfTheConfig(t *testing.T) {
	cfg := DefaultConfig()
	cfg.MetricsIDSetBytes = 64 << 20
	set := Settings{Signal: pipeline.SignalMetrics, Logger: zap.NewNop(), Telemetry: componenttest.NewNopTelemetrySettings()}
	e, err := newWriter(cfg, set, &fakeWriter{})
	require.NoError(t, err)
	t.Cleanup(e.Shutdown)
	assert.Equal(t, (64<<20)/idBytes*4/5, e.maxIDs, "four fifths of the ids that the set holds")
}

func TestSetsOfLogsHaveNoBoundOfIDs(t *testing.T) {
	e, w := newTestWriter(t, Settings{Signal: pipeline.SignalLogs})
	assert.Zero(t, e.maxIDs)
	for _, method := range []string{"GET", "POST", "PUT"} {
		e.WriteLogs(context.Background(), logsOf(t, map[string]any{"service.name": "checkout"}, map[string]any{"http.method": method}))
	}
	assert.Len(t, w.rows, 4, "the row of the resource and one for each set")
}

// The store must have the names and the values that a filter on the stored
// series can match. The metrics exporter stores the labels of a series as
// one JSON map, made from the fingerprints of the resource, the scope and
// the point.
func TestRowsOfASeriesAreTheLabelsThatTheMetricsExporterStores(t *testing.T) {
	values := map[string]any{
		"string": "a", "int": int64(200), "double": 0.5, "bool": true, "empty": "",
		"map": map[string]any{"k": "v"}, "slice": []any{"x", int64(1)}, "bytes": []byte("b"),
		"long": strings.Repeat("x", maxValueBytes+1), "quoted": `a "b" \c`,
	}
	in := func(part string, shared ...string) map[string]any {
		attrs := make(map[string]any)
		for name, v := range values {
			attrs[part+"."+name] = v
		}
		for _, name := range shared {
			attrs[name] = part
		}
		return attrs
	}
	md := pmetric.NewMetrics()
	rm := md.ResourceMetrics().AppendEmpty()
	require.NoError(t, rm.Resource().Attributes().FromRaw(in("resource", "in.all", "in.resource.and.point")))
	sm := rm.ScopeMetrics().AppendEmpty()
	sm.Scope().SetName("otel-go")
	sm.Scope().SetVersion("1.2.0")
	require.NoError(t, sm.Scope().Attributes().FromRaw(in("scope", "in.all", "in.scope.and.point")))
	m := sm.Metrics().AppendEmpty()
	m.SetName("m")
	dp := m.SetEmptyGauge().DataPoints().AppendEmpty()
	require.NoError(t, dp.Attributes().FromRaw(in("point", "in.all", "in.resource.and.point", "in.scope.and.point", "__name__", "le", "quantile")))

	resource := seriesfingerprint.NewFingerprint(seriesfingerprint.ResourceFingerprintType, seriesfingerprint.InitialOffset, rm.Resource().Attributes(), map[string]string{})
	scope := seriesfingerprint.NewFingerprint(seriesfingerprint.ScopeFingerprintType, resource.Hash(), sm.Scope().Attributes(), map[string]string{
		"__scope.name__":       sm.Scope().Name(),
		"__scope.version__":    sm.Scope().Version(),
		"__scope.schema_url__": sm.SchemaUrl(),
	})
	point := seriesfingerprint.NewFingerprint(seriesfingerprint.PointFingerprintType, scope.Hash(), dp.Attributes(), map[string]string{
		"__temporality__": pmetric.AggregationTemporalityUnspecified.String(),
	})
	var stored map[string]string
	require.NoError(t, json.Unmarshal([]byte(seriesfingerprint.NewLabelsAsJSONString("m", point.AttributesAsMap(), scope.AttributesAsMap(), resource.AttributesAsMap())), &stored))
	want := make(map[string]string)
	for name, value := range stored {
		// The names that the exporter adds start with two underscores. An
		// empty or a long value is not stored here.
		if !strings.HasPrefix(name, "__") && value != "" && len(value) <= maxValueBytes {
			want[name] = value
		}
	}
	require.Len(t, want, 3*8+3+2, "eight values for each part, the three names that the parts share, and le and quantile, which are labels of a gauge")

	e, w := newTestWriter(t, Settings{Signal: pipeline.SignalMetrics})
	e.WriteMetrics(context.Background(), md)
	got, ofMetric, ofResource := make(map[string]string), make(map[string]string), make(map[string]string)
	for _, r := range w.rows {
		switch {
		case r.key.name == metricNameField:
			continue
		case r.key.ctx == contextResource && r.key.metricName() != "":
			ofMetric[r.key.name] = r.str
			continue
		case r.key.ctx == contextResource:
			ofResource[r.key.name] = r.str
		}
		require.NotContains(t, got, r.key.name, "a name has one row, of the value that a filter reads")
		got[r.key.name] = r.str
	}
	assert.Equal(t, want, got)
	assert.Equal(t, ofResource, ofMetric, "the metric has the values of the attributes of its resource")

	keys := make(map[string]int)
	for _, k := range w.takeMetricKeys(e) {
		fields := strings.Fields(k)
		require.Len(t, fields, 4)
		keys[fields[2]]++
	}
	for name := range stored {
		if !strings.HasPrefix(name, "__") {
			assert.Equal(t, 1, keys[name], "the key %s has one context", name)
		}
	}
	assert.Len(t, keys, 3*10+3+2)
}

func TestPointThatTheMetricsExporterDoesNotStoreHasNoRows(t *testing.T) {
	testCases := []struct {
		name     string
		metric   func(pmetric.Metric)
		want     []string
		wantKeys []string
	}{
		{
			name: "Gauge_NaN",
			metric: func(m pmetric.Metric) {
				m.SetEmptyGauge().DataPoints().AppendEmpty().SetDoubleValue(math.NaN())
			},
		},
		{
			name: "Histogram_NaNSum",
			metric: func(m pmetric.Metric) {
				m.SetEmptyHistogram().DataPoints().AppendEmpty().SetSum(math.NaN())
			},
		},
		{
			name: "Summary_NaNSum",
			metric: func(m pmetric.Metric) {
				m.SetEmptySummary().DataPoints().AppendEmpty().SetSum(math.NaN())
			},
		},
		{
			name: "Summary_NaNQuantile",
			metric: func(m pmetric.Metric) {
				dp := m.SetEmptySummary().DataPoints().AppendEmpty()
				dp.QuantileValues().AppendEmpty().SetValue(1)
				dp.QuantileValues().AppendEmpty().SetValue(math.NaN())
			},
		},
		{
			name: "ExponentialHistogram_Cumulative",
			metric: func(m pmetric.Metric) {
				m.SetEmptyExponentialHistogram().SetAggregationTemporality(pmetric.AggregationTemporalityCumulative)
				m.ExponentialHistogram().DataPoints().AppendEmpty()
			},
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			e, w := newTestWriter(t, Settings{Signal: pipeline.SignalMetrics})
			md := pmetric.NewMetrics()
			rm := md.ResourceMetrics().AppendEmpty()
			rm.Resource().Attributes().PutStr("service.name", "checkout")
			m := rm.ScopeMetrics().AppendEmpty().Metrics().AppendEmpty()
			m.SetName("m")
			testCase.metric(m)
			e.WriteMetrics(context.Background(), md)
			rows, _ := w.takeMetricRows()
			assert.ElementsMatch(t, append([]string{" resource service.name=checkout"}, testCase.want...), rows)
			assert.ElementsMatch(t, testCase.wantKeys, w.takeMetricKeys(e))
		})
	}
}

// A series that has its rows costs the same for each of its points. So the
// allocations of a push of known series do not grow with its points.
func TestPushOfKnownSeriesAllocatesNothingForEachPoint(t *testing.T) {
	e, _ := newTestWriter(t, Settings{Signal: pipeline.SignalMetrics})
	metricsOf := func(points int) pmetric.Metrics {
		md := pmetric.NewMetrics()
		rm := md.ResourceMetrics().AppendEmpty()
		rm.Resource().Attributes().PutStr("service.name", "checkout")
		m := rm.ScopeMetrics().AppendEmpty().Metrics().AppendEmpty()
		m.SetName("http.server.duration")
		dps := m.SetEmptyHistogram().DataPoints()
		for i := 0; i < points; i++ {
			dp := dps.AppendEmpty()
			dp.Attributes().PutStr("http.route", "/r"+strconv.Itoa(i))
			dp.Attributes().PutInt("http.status_code", 200)
			dp.SetSum(1)
			dp.ExplicitBounds().FromRaw([]float64{1, 5, 10})
		}
		return md
	}
	allocs := func(points int) float64 {
		md := metricsOf(points)
		e.WriteMetrics(context.Background(), md)
		return testing.AllocsPerRun(10, func() { e.WriteMetrics(context.Background(), md) })
	}
	// The race detector makes the pool of pushes drop a push now and then,
	// so the two counts are not always equal. One allocation for a point
	// would be 900 more.
	assert.InDelta(t, allocs(100), allocs(1000), 50)
}
