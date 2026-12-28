package signozclickhousemetrics

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	cmock "github.com/SigNoz/clickhouse-go-mock"
	"github.com/SigNoz/signoz-otel-collector/pkg/changes"
	"github.com/SigNoz/signoz-otel-collector/usage"
	"github.com/google/uuid"
	"go.uber.org/zap/zaptest"

	"github.com/SigNoz/signoz-otel-collector/pkg/pdatagen/pmetricsgen"
	"github.com/stretchr/testify/require"
	"github.com/zeebo/assert"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/exporter/exportertest"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/pipeline"
	"go.opentelemetry.io/otel/metric/noop"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	internalmetadata "github.com/SigNoz/signoz-otel-collector/exporter/signozclickhousemetrics/internal/metadata"
	pkgfingerprint "github.com/SigNoz/signoz-otel-collector/internal/common/fingerprint"
)

func Test_prepareBatchGauge(t *testing.T) {
	metrics := pmetricsgen.GenerateGaugeMetrics(1, 1, 1, 1, 1, 0, 0)
	exp, err := NewClickHouseExporter(
		WithLogger(zap.NewNop()),
		WithConfig(&Config{}),
		WithMeter(noop.NewMeterProvider().Meter(internalmetadata.ScopeName)),
	)
	require.NoError(t, err)
	batch := exp.prepareBatch(context.Background(), metrics)
	assert.NotNil(t, batch)
	expectedSamples := []sample{
		{
			env:         "",
			temporality: pmetric.AggregationTemporalityUnspecified,
			metricName:  "system.memory.usage0",
			unixMilli:   1727286182000,
			value:       0,
		},
	}
	assert.Equal(t, len(expectedSamples), len(batch.samples))

	for idx, sample := range expectedSamples {
		curSample := batch.samples[idx]
		assert.Equal(t, sample.env, curSample.env)
		assert.Equal(t, sample.temporality, curSample.temporality)
		assert.Equal(t, sample.metricName, curSample.metricName)
		assert.Equal(t, sample.unixMilli, curSample.unixMilli)
		assert.Equal(t, sample.value, curSample.value)
	}

	expectedTs := []ts{
		{
			env:           "",
			temporality:   pmetric.AggregationTemporalityUnspecified,
			metricName:    "system.memory.usage0",
			description:   "memory usage of the host",
			unit:          "bytes",
			typ:           pmetric.MetricTypeGauge,
			isMonotonic:   false,
			unixMilli:     1727286182000,
			labels:        "{\"__name__\":\"system.memory.usage0\",\"__scope.name__\":\"go.signoz.io/app/reader\",\"__scope.schema_url__\":\"scope.schema_url\",\"__scope.version__\":\"1.0.0\",\"__temporality__\":\"Unspecified\",\"gauge.attr_0\":\"1\",\"resource.attr_0\":\"value0\",\"scope.attr_0\":\"value0\"}",
			attrs:         map[string]string{"__temporality__": "Unspecified", "gauge.attr_0": "1"},
			scopeAttrs:    map[string]string{"__scope.name__": "go.signoz.io/app/reader", "__scope.schema_url__": "scope.schema_url", "__scope.version__": "1.0.0", "scope.attr_0": "value0"},
			resourceAttrs: map[string]string{"resource.attr_0": "value0"},
		},
	}
	assert.Equal(t, len(expectedTs), len(batch.ts))

	for idx, ts := range expectedTs {
		currentTs := batch.ts[idx]

		assert.Equal(t, ts.env, currentTs.env)
		assert.Equal(t, ts.temporality, currentTs.temporality)
		assert.Equal(t, ts.metricName, currentTs.metricName)
		assert.Equal(t, ts.description, currentTs.description)
		assert.Equal(t, ts.unit, currentTs.unit)
		assert.Equal(t, ts.typ, currentTs.typ)
		assert.Equal(t, ts.isMonotonic, currentTs.isMonotonic)
		assert.Equal(t, ts.unixMilli, currentTs.unixMilli)
		assert.Equal(t, ts.labels, currentTs.labels)
		assert.Equal(t, ts.attrs, currentTs.attrs)
		assert.Equal(t, ts.scopeAttrs, currentTs.scopeAttrs)
		assert.Equal(t, ts.resourceAttrs, currentTs.resourceAttrs)
	}
}

func Test_prepareBatchSum(t *testing.T) {
	metrics := pmetricsgen.GenerateSumMetrics(1, 1, 1, 1, 1, 0, 0)
	exp, err := NewClickHouseExporter(
		WithLogger(zap.NewNop()),
		WithConfig(&Config{}),
		WithMeter(noop.NewMeterProvider().Meter(internalmetadata.ScopeName)),
	)
	require.NoError(t, err)
	batch := exp.prepareBatch(context.Background(), metrics)
	assert.NotNil(t, batch)
	expectedSamples := []sample{
		{
			env:         "",
			temporality: pmetric.AggregationTemporalityCumulative,
			metricName:  "system.cpu.time0",
			unixMilli:   1727286182000,
			value:       0,
		},
	}
	assert.Equal(t, len(expectedSamples), len(batch.samples))

	for idx, sample := range expectedSamples {
		curSample := batch.samples[idx]
		assert.Equal(t, sample.env, curSample.env)
		assert.Equal(t, sample.temporality, curSample.temporality)
		assert.Equal(t, sample.metricName, curSample.metricName)
		assert.Equal(t, sample.unixMilli, curSample.unixMilli)
		assert.Equal(t, sample.value, curSample.value)
	}

	expectedTs := []ts{
		{
			env:           "",
			temporality:   pmetric.AggregationTemporalityCumulative,
			metricName:    "system.cpu.time0",
			description:   "cpu time of the host",
			unit:          "s",
			typ:           pmetric.MetricTypeSum,
			isMonotonic:   true,
			unixMilli:     1727286182000,
			labels:        "{\"__name__\":\"system.cpu.time0\",\"__scope.name__\":\"go.signoz.io/app/reader\",\"__scope.schema_url__\":\"scope.schema_url\",\"__scope.version__\":\"1.0.0\",\"__temporality__\":\"Cumulative\",\"resource.attr_0\":\"value0\",\"scope.attr_0\":\"value0\",\"sum.attr_0\":\"1\"}",
			attrs:         map[string]string{"__temporality__": "Cumulative", "sum.attr_0": "1"},
			scopeAttrs:    map[string]string{"__scope.name__": "go.signoz.io/app/reader", "__scope.schema_url__": "scope.schema_url", "__scope.version__": "1.0.0", "scope.attr_0": "value0"},
			resourceAttrs: map[string]string{"resource.attr_0": "value0"},
		},
	}
	assert.Equal(t, len(expectedTs), len(batch.ts))

	for idx, ts := range expectedTs {
		currentTs := batch.ts[idx]

		assert.Equal(t, ts.env, currentTs.env)
		assert.Equal(t, ts.temporality, currentTs.temporality)
		assert.Equal(t, ts.metricName, currentTs.metricName)
		assert.Equal(t, ts.description, currentTs.description)
		assert.Equal(t, ts.unit, currentTs.unit)
		assert.Equal(t, ts.typ, currentTs.typ)
		assert.Equal(t, ts.isMonotonic, currentTs.isMonotonic)
		assert.Equal(t, ts.unixMilli, currentTs.unixMilli)
		assert.Equal(t, ts.labels, currentTs.labels)
		assert.Equal(t, ts.attrs, currentTs.attrs)
		assert.Equal(t, ts.scopeAttrs, currentTs.scopeAttrs)
		assert.Equal(t, ts.resourceAttrs, currentTs.resourceAttrs)
	}
}

func Test_prepareBatchHistogram(t *testing.T) {
	metrics := pmetricsgen.GenerateHistogramMetrics(1, 1, 1, 1, 1, 20, 20, 0, 0)
	exp, err := NewClickHouseExporter(
		WithLogger(zap.NewNop()),
		WithConfig(&Config{}),
		WithMeter(noop.NewMeterProvider().Meter(internalmetadata.ScopeName)),
	)
	require.NoError(t, err)
	batch := exp.prepareBatch(context.Background(), metrics)
	assert.NotNil(t, batch)
	// there should be 4 (count, sum, min, max) + 20 (for each bucket) + 1 (for the inf bucket) = 25 samples
	expectedSamples := []sample{
		{
			env:         "",
			temporality: pmetric.AggregationTemporalityCumulative,
			metricName:  "http.server.duration0.count",
			unixMilli:   1727286182000,
			value:       30,
		},
		{
			env:         "",
			temporality: pmetric.AggregationTemporalityCumulative,
			metricName:  "http.server.duration0.sum",
			unixMilli:   1727286182000,
			value:       35,
		},
		{
			env:         "",
			temporality: pmetric.AggregationTemporalityUnspecified,
			metricName:  "http.server.duration0.min",
			unixMilli:   1727286182000,
			value:       0,
		},
		{
			env:         "",
			temporality: pmetric.AggregationTemporalityUnspecified,
			metricName:  "http.server.duration0.max",
			unixMilli:   1727286182000,
			value:       12,
		},
	}
	cumulativeCount := 0
	// 20 buckets
	for i := 0; i < 20; i++ {
		cumulativeCount += 1
		if i == 5 || i == 12 {
			cumulativeCount += i - 1
		}
		expectedSamples = append(expectedSamples, sample{
			env:         "",
			temporality: pmetric.AggregationTemporalityCumulative,
			metricName:  "http.server.duration0.bucket",
			unixMilli:   1727286182000,
			value:       float64(cumulativeCount),
		})
	}

	// 1 for the inf bucket
	expectedSamples = append(expectedSamples, sample{
		env:         "",
		temporality: pmetric.AggregationTemporalityCumulative,
		metricName:  "http.server.duration0.bucket",
		unixMilli:   1727286182000,
		value:       30,
	})

	assert.Equal(t, len(expectedSamples), len(batch.samples))

	for idx, sample := range expectedSamples {
		curSample := batch.samples[idx]
		assert.Equal(t, sample.env, curSample.env)
		assert.Equal(t, sample.temporality, curSample.temporality)
		assert.Equal(t, sample.metricName, curSample.metricName)
		assert.Equal(t, sample.unixMilli, curSample.unixMilli)
		assert.Equal(t, sample.value, curSample.value)
	}

	// 4 ts for count, sum, min, max
	expectedTs := []ts{
		{
			env:           "",
			temporality:   pmetric.AggregationTemporalityCumulative,
			metricName:    "http.server.duration0.count",
			description:   "server duration of the http server",
			unit:          "1",
			typ:           pmetric.MetricTypeSum,
			isMonotonic:   false,
			unixMilli:     1727286182000,
			labels:        "{\"__name__\":\"http.server.duration0.count\",\"__scope.name__\":\"go.signoz.io/app/reader\",\"__scope.schema_url__\":\"scope.schema_url\",\"__scope.version__\":\"1.0.0\",\"__temporality__\":\"Cumulative\",\"histogram.attr_0\":\"1\",\"resource.attr_0\":\"value0\",\"scope.attr_0\":\"value0\"}",
			attrs:         map[string]string{"__temporality__": "Cumulative", "histogram.attr_0": "1"},
			scopeAttrs:    map[string]string{"__scope.name__": "go.signoz.io/app/reader", "__scope.schema_url__": "scope.schema_url", "__scope.version__": "1.0.0", "scope.attr_0": "value0"},
			resourceAttrs: map[string]string{"resource.attr_0": "value0"},
		},
		{
			env:           "",
			temporality:   pmetric.AggregationTemporalityCumulative,
			metricName:    "http.server.duration0.sum",
			description:   "server duration of the http server",
			unit:          "ms",
			typ:           pmetric.MetricTypeSum,
			isMonotonic:   false,
			unixMilli:     1727286182000,
			labels:        "{\"__name__\":\"http.server.duration0.sum\",\"__scope.name__\":\"go.signoz.io/app/reader\",\"__scope.schema_url__\":\"scope.schema_url\",\"__scope.version__\":\"1.0.0\",\"histogram.attr_0\":\"1\",\"resource.attr_0\":\"value0\",\"scope.attr_0\":\"value0\"}",
			attrs:         map[string]string{"histogram.attr_0": "1"},
			scopeAttrs:    map[string]string{"__scope.name__": "go.signoz.io/app/reader", "__scope.schema_url__": "scope.schema_url", "__scope.version__": "1.0.0", "scope.attr_0": "value0"},
			resourceAttrs: map[string]string{"resource.attr_0": "value0"},
		},
		{
			env:           "",
			temporality:   pmetric.AggregationTemporalityUnspecified,
			metricName:    "http.server.duration0.min",
			description:   "server duration of the http server",
			unit:          "ms",
			typ:           pmetric.MetricTypeGauge,
			isMonotonic:   false,
			unixMilli:     1727286182000,
			labels:        "{\"__name__\":\"http.server.duration0.min\",\"__scope.name__\":\"go.signoz.io/app/reader\",\"__scope.schema_url__\":\"scope.schema_url\",\"__scope.version__\":\"1.0.0\",\"histogram.attr_0\":\"1\",\"resource.attr_0\":\"value0\",\"scope.attr_0\":\"value0\"}",
			attrs:         map[string]string{"histogram.attr_0": "1"},
			scopeAttrs:    map[string]string{"__scope.name__": "go.signoz.io/app/reader", "__scope.schema_url__": "scope.schema_url", "__scope.version__": "1.0.0", "scope.attr_0": "value0"},
			resourceAttrs: map[string]string{"resource.attr_0": "value0"},
		},
		{
			env:           "",
			temporality:   pmetric.AggregationTemporalityUnspecified,
			metricName:    "http.server.duration0.max",
			description:   "server duration of the http server",
			unit:          "ms",
			typ:           pmetric.MetricTypeGauge,
			isMonotonic:   false,
			unixMilli:     1727286182000,
			labels:        "{\"__name__\":\"http.server.duration0.max\",\"__scope.name__\":\"go.signoz.io/app/reader\",\"__scope.schema_url__\":\"scope.schema_url\",\"__scope.version__\":\"1.0.0\",\"histogram.attr_0\":\"1\",\"resource.attr_0\":\"value0\",\"scope.attr_0\":\"value0\"}",
			attrs:         map[string]string{"histogram.attr_0": "1"},
			scopeAttrs:    map[string]string{"__scope.name__": "go.signoz.io/app/reader", "__scope.schema_url__": "scope.schema_url", "__scope.version__": "1.0.0", "scope.attr_0": "value0"},
			resourceAttrs: map[string]string{"resource.attr_0": "value0"},
		},
	}

	// 20 buckets, one separate ts for each bucket
	for i := 0; i < 20; i++ {
		expectedTs = append(expectedTs, ts{
			env:           "",
			temporality:   pmetric.AggregationTemporalityCumulative,
			metricName:    "http.server.duration0.bucket",
			description:   "server duration of the http server",
			unit:          "ms",
			typ:           pmetric.MetricTypeHistogram,
			isMonotonic:   false,
			unixMilli:     1727286182000,
			labels:        fmt.Sprintf("{\"__name__\":\"http.server.duration0.bucket\",\"__scope.name__\":\"go.signoz.io/app/reader\",\"__scope.schema_url__\":\"scope.schema_url\",\"__scope.version__\":\"1.0.0\",\"le\":\"%d\",\"histogram.attr_0\":\"1\",\"resource.attr_0\":\"value0\",\"scope.attr_0\":\"value0\"}", i),
			attrs:         map[string]string{"histogram.attr_0": "1", "le": strconv.Itoa(i)},
			scopeAttrs:    map[string]string{"__scope.name__": "go.signoz.io/app/reader", "__scope.schema_url__": "scope.schema_url", "__scope.version__": "1.0.0", "scope.attr_0": "value0"},
			resourceAttrs: map[string]string{"resource.attr_0": "value0"},
		})
	}

	// add le=+Inf sample
	expectedTs = append(expectedTs, ts{
		env:           "",
		temporality:   pmetric.AggregationTemporalityCumulative,
		metricName:    "http.server.duration0.bucket",
		description:   "server duration of the http server",
		unit:          "ms",
		typ:           pmetric.MetricTypeHistogram,
		isMonotonic:   false,
		unixMilli:     1727286182000,
		labels:        "{\"__name__\":\"http.server.duration0.bucket\",\"__scope.name__\":\"go.signoz.io/app/reader\",\"__scope.schema_url__\":\"scope.schema_url\",\"__scope.version__\":\"1.0.0\",\"le\":\"+Inf\",\"histogram.attr_0\":\"1\",\"resource.attr_0\":\"value0\",\"scope.attr_0\":\"value0\"}",
		attrs:         map[string]string{"histogram.attr_0": "1", "le": "+Inf"},
		scopeAttrs:    map[string]string{"__scope.name__": "go.signoz.io/app/reader", "__scope.schema_url__": "scope.schema_url", "__scope.version__": "1.0.0", "scope.attr_0": "value0"},
		resourceAttrs: map[string]string{"resource.attr_0": "value0"},
	})

	for idx, ts := range expectedTs {
		currentTs := batch.ts[idx]

		assert.Equal(t, ts.env, currentTs.env)
		assert.Equal(t, ts.temporality, currentTs.temporality)
		assert.Equal(t, ts.metricName, currentTs.metricName)
		assert.Equal(t, ts.description, currentTs.description)
		assert.Equal(t, ts.unit, currentTs.unit)
		assert.Equal(t, ts.typ, currentTs.typ)
	}

	// deduplicated within the batch by ClickHouse identity
	// expect 56 metadata rows: 31 point (count/sum/min/max=2 each, bucket=23) + 25 resource/scope (5 metrics x 5)
	assert.Equal(t, len(batch.metadata), (2+2+2+2+(1+1+21))+5*(1+4))
	for _, item := range batch.metadata {
		validSuffix := false
		if strings.HasSuffix(item.metricName, countSuffix) || strings.HasSuffix(item.metricName, sumSuffix) {
			validSuffix = true
			assert.Equal(t, item.temporality, pmetric.AggregationTemporalityCumulative)
			assert.Equal(t, item.typ, pmetric.MetricTypeSum)
		}
		if strings.HasSuffix(item.metricName, bucketSuffix) {
			validSuffix = true
			assert.Equal(t, item.temporality, pmetric.AggregationTemporalityCumulative)
			assert.Equal(t, item.typ, pmetric.MetricTypeHistogram)
		}
		if strings.HasSuffix(item.metricName, minSuffix) || strings.HasSuffix(item.metricName, maxSuffix) {
			validSuffix = true
			assert.Equal(t, item.temporality, pmetric.AggregationTemporalityUnspecified)
			assert.Equal(t, item.typ, pmetric.MetricTypeGauge)
		}
		assert.True(t, validSuffix)
	}
}

func Test_prepareBatchExponentialHistogram(t *testing.T) {
	metrics := pmetricsgen.GenerateExponentialHistogramMetrics(2, 1, 1, 1, 1, 22, 0, 0)
	exp, err := NewClickHouseExporter(
		WithEnableExpHist(true),
		WithLogger(zap.NewNop()),
		WithConfig(&Config{}),
		WithMeter(noop.NewMeterProvider().Meter(internalmetadata.ScopeName)),
	)
	require.NoError(t, err)
	batch := exp.prepareBatch(context.Background(), metrics)
	assert.NotNil(t, batch)

	expectedSamples := []sample{
		{
			env:         "",
			temporality: pmetric.AggregationTemporalityDelta,
			metricName:  "http.server.duration1.count",
			unixMilli:   1727286182000,
			value:       1,
		},
		{
			env:         "",
			temporality: pmetric.AggregationTemporalityDelta,
			metricName:  "http.server.duration1.sum",
			unixMilli:   1727286182000,
			value:       1,
		},
		{
			env:         "",
			temporality: pmetric.AggregationTemporalityUnspecified,
			metricName:  "http.server.duration1.min",
			unixMilli:   1727286182000,
			value:       0,
		},
		{
			env:         "",
			temporality: pmetric.AggregationTemporalityUnspecified,
			metricName:  "http.server.duration1.max",
			unixMilli:   1727286182000,
			value:       1,
		},
	}

	for idx, sample := range expectedSamples {
		curSample := batch.samples[idx]
		assert.Equal(t, sample.env, curSample.env)
		assert.Equal(t, sample.temporality, curSample.temporality)
		assert.Equal(t, sample.metricName, curSample.metricName)
		assert.Equal(t, sample.unixMilli, curSample.unixMilli)
		assert.Equal(t, sample.value, curSample.value)
	}

	// metadata
	// count, sum, min, max
	// 1 => resource attr
	// 4 => scope attr + __scope.version__ + __scope.schema_url__ + __scope.name__
	// 2 => point attr + __temporality__

	assert.Equal(t, len(batch.metadata), 4*(1+4+2))
	for _, item := range batch.metadata {
		metaSuffix := false
		if strings.HasSuffix(item.metricName, countSuffix) || strings.HasSuffix(item.metricName, sumSuffix) {
			metaSuffix = true
			assert.Equal(t, item.temporality, pmetric.AggregationTemporalityDelta)
			assert.Equal(t, item.typ, pmetric.MetricTypeSum)
		}
		if strings.HasSuffix(item.metricName, minSuffix) || strings.HasSuffix(item.metricName, maxSuffix) {
			metaSuffix = true
			assert.Equal(t, item.temporality, pmetric.AggregationTemporalityUnspecified)
			assert.Equal(t, item.typ, pmetric.MetricTypeGauge)
		}
		assert.True(t, metaSuffix)
	}
}

func Test_prepareBatchSummary(t *testing.T) {
	metrics := pmetricsgen.GenerateSummaryMetrics(1, 2, 1, 1, 1, 1, 0, 0)
	exp, err := NewClickHouseExporter(
		WithLogger(zap.NewNop()),
		WithConfig(&Config{}),
		WithMeter(noop.NewMeterProvider().Meter(internalmetadata.ScopeName)),
	)
	require.NoError(t, err)
	batch := exp.prepareBatch(context.Background(), metrics)
	assert.NotNil(t, batch)

	expectedSamples := []sample{
		{
			env:         "",
			temporality: pmetric.AggregationTemporalityCumulative,
			metricName:  "zk.duration0.count",
			unixMilli:   1727286182000,
			value:       0,
		},
		{
			env:         "",
			temporality: pmetric.AggregationTemporalityCumulative,
			metricName:  "zk.duration0.sum",
			unixMilli:   1727286182000,
			value:       0,
		},
		{
			env:         "",
			temporality: pmetric.AggregationTemporalityUnspecified,
			metricName:  "zk.duration0.quantile",
			unixMilli:   1727286182000,
			value:       0,
		},
		{
			env:         "",
			temporality: pmetric.AggregationTemporalityCumulative,
			metricName:  "zk.duration0.count",
			unixMilli:   1727286183000,
			value:       1,
		},
		{
			env:         "",
			temporality: pmetric.AggregationTemporalityCumulative,
			metricName:  "zk.duration0.sum",
			unixMilli:   1727286183000,
			value:       1,
		},
		{
			env:         "",
			temporality: pmetric.AggregationTemporalityUnspecified,
			metricName:  "zk.duration0.quantile",
			unixMilli:   1727286183000,
			value:       1,
		},
	}

	for idx, sample := range expectedSamples {
		curSample := batch.samples[idx]
		assert.Equal(t, sample.env, curSample.env)
		assert.Equal(t, sample.temporality, curSample.temporality)
		assert.Equal(t, sample.metricName, curSample.metricName)
		assert.Equal(t, sample.unixMilli, curSample.unixMilli)
		assert.Equal(t, sample.value, curSample.value)
	}

	// deduplicated within the batch by ClickHouse identity
	// expect 22 metadata rows: 7 point (count=2, sum=2, quantile=3; 2 datapoints collapse) + 15 resource/scope (3 metrics x 5)
	assert.Equal(t, len(batch.metadata), (2+2+3)+3*(1+4))
	for _, item := range batch.metadata {
		validSuffix := false
		if strings.HasSuffix(item.metricName, countSuffix) || strings.HasSuffix(item.metricName, sumSuffix) {
			validSuffix = true
			assert.Equal(t, item.temporality, pmetric.AggregationTemporalityCumulative)
			assert.Equal(t, item.typ, pmetric.MetricTypeSum)
		}
		if strings.HasSuffix(item.metricName, quantilesSuffix) {
			validSuffix = true
			assert.Equal(t, item.temporality, pmetric.AggregationTemporalityUnspecified)
			assert.Equal(t, item.typ, pmetric.MetricTypeSummary)
		}
		assert.True(t, validSuffix)
	}
}

func Benchmark_prepareBatchGauge(b *testing.B) {
	// 10k gauge metrics * 10 data points = 100k data point in total
	// each with 30 total attributes
	metrics := pmetricsgen.GenerateGaugeMetrics(10000, 10, 10, 10, 10, 0, 0)
	b.ResetTimer()
	b.ReportAllocs()
	exp, err := NewClickHouseExporter(
		WithLogger(zap.NewNop()),
		WithConfig(&Config{}),
		WithMeter(noop.NewMeterProvider().Meter(internalmetadata.ScopeName)),
	)
	require.NoError(b, err)
	for i := 0; i < b.N; i++ {
		exp.prepareBatch(context.Background(), metrics)
	}
}

func Benchmark_prepareBatchSum(b *testing.B) {
	// 10k sum * 10 data points = 100k data point in total
	// each with 30 total attributes
	metrics := pmetricsgen.GenerateSumMetrics(10000, 10, 10, 10, 10, 0, 0)
	b.ResetTimer()
	b.ReportAllocs()
	exp, err := NewClickHouseExporter(
		WithLogger(zap.NewNop()),
		WithConfig(&Config{}),
		WithMeter(noop.NewMeterProvider().Meter(internalmetadata.ScopeName)),
	)
	require.NoError(b, err)
	for i := 0; i < b.N; i++ {
		exp.prepareBatch(context.Background(), metrics)
	}
}

func Benchmark_prepareBatchHistogram(b *testing.B) {
	// 1k histogram * 10 datapoints * 20 buckets = 200k samples in total
	// each with 30 total attributes
	metrics := pmetricsgen.GenerateHistogramMetrics(1000, 10, 10, 10, 10, 20, 20, 0, 0)
	b.ResetTimer()
	b.ReportAllocs()
	exp, err := NewClickHouseExporter(
		WithLogger(zap.NewNop()),
		WithConfig(&Config{}),
		WithMeter(noop.NewMeterProvider().Meter(internalmetadata.ScopeName)),
	)
	require.NoError(b, err)
	for i := 0; i < b.N; i++ {
		exp.prepareBatch(context.Background(), metrics)
	}
}

func Benchmark_prepareBatchExponentialHistogram(b *testing.B) {
	// 1k histogram * 10 datapoints * (20 positive + 20 negative) buckets = 400k samples in total
	// each with 30 total attributes
	metrics := pmetricsgen.GenerateExponentialHistogramMetrics(10000, 10, 10, 10, 10, 0, 0, 0)
	b.ResetTimer()
	b.ReportAllocs()
	exp, err := NewClickHouseExporter(
		WithEnableExpHist(true),
		WithLogger(zap.NewNop()),
		WithConfig(&Config{}),
		WithMeter(noop.NewMeterProvider().Meter(internalmetadata.ScopeName)),
	)
	require.NoError(b, err)
	for i := 0; i < b.N; i++ {
		exp.prepareBatch(context.Background(), metrics)
	}
}

func Benchmark_prepareBatchSummary(b *testing.B) {
	// 10k summary * 10 datapoints = 100k+ samples in total
	// each with 30 total attributes
	metrics := pmetricsgen.GenerateSummaryMetrics(10000, 10, 10, 10, 10, 0, 0, 0)
	b.ResetTimer()
	b.ReportAllocs()
	exp, err := NewClickHouseExporter(
		WithLogger(zap.NewNop()),
		WithConfig(&Config{}),
		WithMeter(noop.NewMeterProvider().Meter(internalmetadata.ScopeName)),
	)
	require.NoError(b, err)
	for i := 0; i < b.N; i++ {
		exp.prepareBatch(context.Background(), metrics)
	}
}

func Test_prepareBatchGaugeWithNan(t *testing.T) {
	metrics := pmetricsgen.GenerateGaugeMetrics(2, 5, 7, 9, 2, 5, 0)
	exp, err := NewClickHouseExporter(
		WithLogger(zap.NewNop()),
		WithConfig(&Config{}),
		WithMeter(noop.NewMeterProvider().Meter(internalmetadata.ScopeName)),
	)
	require.NoError(t, err)
	batch := exp.prepareBatch(context.Background(), metrics)
	assert.Equal(t, 0, len(batch.samples))
	assert.Equal(t, 0, len(batch.ts))
}

func Test_prepareBatchGaugeWithStaleNan(t *testing.T) {
	metrics := pmetricsgen.GenerateGaugeMetrics(1, 1, 1, 1, 1, 0, 1)
	exp, err := NewClickHouseExporter(
		WithLogger(zap.NewNop()),
		WithConfig(&Config{}),
		WithMeter(noop.NewMeterProvider().Meter(internalmetadata.ScopeName)),
	)
	require.NoError(t, err)
	batch := exp.prepareBatch(context.Background(), metrics)
	expectedSamples := []sample{
		{
			env:         "",
			temporality: pmetric.AggregationTemporalityUnspecified,
			metricName:  "system.memory.usage0",
			unixMilli:   1727286182000,
			value:       0,
			flags:       1,
		},
	}
	assert.Equal(t, len(expectedSamples), len(batch.samples))

	for idx, sample := range expectedSamples {
		curSample := batch.samples[idx]
		assert.Equal(t, sample.env, curSample.env)
		assert.Equal(t, sample.temporality, curSample.temporality)
		assert.Equal(t, sample.metricName, curSample.metricName)
		assert.Equal(t, sample.unixMilli, curSample.unixMilli)
		assert.Equal(t, sample.value, curSample.value)
		assert.Equal(t, sample.flags, curSample.flags)
	}
}

func Test_prepareBatchHistogramWithNoRecordedValue(t *testing.T) {
	metrics := pmetricsgen.GenerateHistogramMetrics(1, 1, 1, 1, 1, 20, 20, 0, 1)
	exp, err := NewClickHouseExporter(
		WithLogger(zap.NewNop()),
		WithConfig(&Config{}),
		WithMeter(noop.NewMeterProvider().Meter(internalmetadata.ScopeName)),
	)
	require.NoError(t, err)
	batch := exp.prepareBatch(context.Background(), metrics)
	assert.NotNil(t, batch)
	// there should be 4 (count, sum, min, max) + 20 (for each bucket) + 1 (for the inf bucket) = 25 samples
	expectedSamples := []sample{
		{
			env:         "",
			temporality: pmetric.AggregationTemporalityCumulative,
			metricName:  "http.server.duration0.count",
			unixMilli:   1727286182000,
			value:       30,
			flags:       1,
		},
		{
			env:         "",
			temporality: pmetric.AggregationTemporalityCumulative,
			metricName:  "http.server.duration0.sum",
			unixMilli:   1727286182000,
			value:       35,
			flags:       1,
		},
		{
			env:         "",
			temporality: pmetric.AggregationTemporalityUnspecified,
			metricName:  "http.server.duration0.min",
			unixMilli:   1727286182000,
			value:       0,
			flags:       1,
		},
		{
			env:         "",
			temporality: pmetric.AggregationTemporalityUnspecified,
			metricName:  "http.server.duration0.max",
			unixMilli:   1727286182000,
			value:       12,
			flags:       1,
		},
	}
	cumulativeCount := 0
	// 20 buckets
	for i := 0; i < 20; i++ {
		cumulativeCount += 1
		if i == 5 || i == 12 {
			cumulativeCount += i - 1
		}
		expectedSamples = append(expectedSamples, sample{
			env:         "",
			temporality: pmetric.AggregationTemporalityCumulative,
			metricName:  "http.server.duration0.bucket",
			unixMilli:   1727286182000,
			value:       float64(cumulativeCount),
			flags:       1,
		})
	}

	// 1 for the inf bucket
	expectedSamples = append(expectedSamples, sample{
		env:         "",
		temporality: pmetric.AggregationTemporalityCumulative,
		metricName:  "http.server.duration0.bucket",
		unixMilli:   1727286182000,
		value:       30,
		flags:       1,
	})

	assert.Equal(t, len(expectedSamples), len(batch.samples))

	for idx, sample := range expectedSamples {
		curSample := batch.samples[idx]
		assert.Equal(t, sample.env, curSample.env)
		assert.Equal(t, sample.temporality, curSample.temporality)
		assert.Equal(t, sample.metricName, curSample.metricName)
		assert.Equal(t, sample.unixMilli, curSample.unixMilli)
		assert.Equal(t, sample.value, curSample.value)
		assert.Equal(t, sample.flags, curSample.flags)
	}

	// 4 ts for count, sum, min, max
	expectedTs := []ts{
		{
			env:           "",
			temporality:   pmetric.AggregationTemporalityCumulative,
			metricName:    "http.server.duration0.count",
			description:   "server duration of the http server",
			unit:          "1",
			typ:           pmetric.MetricTypeSum,
			isMonotonic:   false,
			unixMilli:     1727286182000,
			labels:        "{\"__name__\":\"http.server.duration0.count\",\"__scope.name__\":\"go.signoz.io/app/reader\",\"__scope.schema_url__\":\"scope.schema_url\",\"__scope.version__\":\"1.0.0\",\"__temporality__\":\"Cumulative\",\"histogram.attr_0\":\"1\",\"resource.attr_0\":\"value0\",\"scope.attr_0\":\"value0\"}",
			attrs:         map[string]string{"__temporality__": "Cumulative", "histogram.attr_0": "1"},
			scopeAttrs:    map[string]string{"__scope.name__": "go.signoz.io/app/reader", "__scope.schema_url__": "scope.schema_url", "__scope.version__": "1.0.0", "scope.attr_0": "value0"},
			resourceAttrs: map[string]string{"resource.attr_0": "value0"},
		},
		{
			env:           "",
			temporality:   pmetric.AggregationTemporalityCumulative,
			metricName:    "http.server.duration0.sum",
			description:   "server duration of the http server",
			unit:          "ms",
			typ:           pmetric.MetricTypeSum,
			isMonotonic:   false,
			unixMilli:     1727286182000,
			labels:        "{\"__name__\":\"http.server.duration0.sum\",\"__scope.name__\":\"go.signoz.io/app/reader\",\"__scope.schema_url__\":\"scope.schema_url\",\"__scope.version__\":\"1.0.0\",\"histogram.attr_0\":\"1\",\"resource.attr_0\":\"value0\",\"scope.attr_0\":\"value0\"}",
			attrs:         map[string]string{"histogram.attr_0": "1"},
			scopeAttrs:    map[string]string{"__scope.name__": "go.signoz.io/app/reader", "__scope.schema_url__": "scope.schema_url", "__scope.version__": "1.0.0", "scope.attr_0": "value0"},
			resourceAttrs: map[string]string{"resource.attr_0": "value0"},
		},
		{
			env:           "",
			temporality:   pmetric.AggregationTemporalityUnspecified,
			metricName:    "http.server.duration0.min",
			description:   "server duration of the http server",
			unit:          "ms",
			typ:           pmetric.MetricTypeGauge,
			isMonotonic:   false,
			unixMilli:     1727286182000,
			labels:        "{\"__name__\":\"http.server.duration0.min\",\"__scope.name__\":\"go.signoz.io/app/reader\",\"__scope.schema_url__\":\"scope.schema_url\",\"__scope.version__\":\"1.0.0\",\"histogram.attr_0\":\"1\",\"resource.attr_0\":\"value0\",\"scope.attr_0\":\"value0\"}",
			attrs:         map[string]string{"histogram.attr_0": "1"},
			scopeAttrs:    map[string]string{"__scope.name__": "go.signoz.io/app/reader", "__scope.schema_url__": "scope.schema_url", "__scope.version__": "1.0.0", "scope.attr_0": "value0"},
			resourceAttrs: map[string]string{"resource.attr_0": "value0"},
		},
		{
			env:           "",
			temporality:   pmetric.AggregationTemporalityUnspecified,
			metricName:    "http.server.duration0.max",
			description:   "server duration of the http server",
			unit:          "ms",
			typ:           pmetric.MetricTypeGauge,
			isMonotonic:   false,
			unixMilli:     1727286182000,
			labels:        "{\"__name__\":\"http.server.duration0.max\",\"__scope.name__\":\"go.signoz.io/app/reader\",\"__scope.schema_url__\":\"scope.schema_url\",\"__scope.version__\":\"1.0.0\",\"histogram.attr_0\":\"1\",\"resource.attr_0\":\"value0\",\"scope.attr_0\":\"value0\"}",
			attrs:         map[string]string{"histogram.attr_0": "1"},
			scopeAttrs:    map[string]string{"__scope.name__": "go.signoz.io/app/reader", "__scope.schema_url__": "scope.schema_url", "__scope.version__": "1.0.0", "scope.attr_0": "value0"},
			resourceAttrs: map[string]string{"resource.attr_0": "value0"},
		},
	}

	// 20 buckets, one separate ts for each bucket
	for i := 0; i < 20; i++ {
		expectedTs = append(expectedTs, ts{
			env:           "",
			temporality:   pmetric.AggregationTemporalityCumulative,
			metricName:    "http.server.duration0.bucket",
			description:   "server duration of the http server",
			unit:          "ms",
			typ:           pmetric.MetricTypeHistogram,
			isMonotonic:   false,
			unixMilli:     1727286182000,
			labels:        fmt.Sprintf("{\"__name__\":\"http.server.duration0.bucket\",\"__scope.name__\":\"go.signoz.io/app/reader\",\"__scope.schema_url__\":\"scope.schema_url\",\"__scope.version__\":\"1.0.0\",\"le\":\"%d\",\"histogram.attr_0\":\"1\",\"resource.attr_0\":\"value0\",\"scope.attr_0\":\"value0\"}", i),
			attrs:         map[string]string{"histogram.attr_0": "1", "le": strconv.Itoa(i)},
			scopeAttrs:    map[string]string{"__scope.name__": "go.signoz.io/app/reader", "__scope.schema_url__": "scope.schema_url", "__scope.version__": "1.0.0", "scope.attr_0": "value0"},
			resourceAttrs: map[string]string{"resource.attr_0": "value0"},
		})
	}

	// add le=+Inf sample
	expectedTs = append(expectedTs, ts{
		env:           "",
		temporality:   pmetric.AggregationTemporalityCumulative,
		metricName:    "http.server.duration0.bucket",
		description:   "server duration of the http server",
		unit:          "ms",
		typ:           pmetric.MetricTypeHistogram,
		isMonotonic:   false,
		unixMilli:     1727286182000,
		labels:        "{\"__name__\":\"http.server.duration0.bucket\",\"__scope.name__\":\"go.signoz.io/app/reader\",\"__scope.schema_url__\":\"scope.schema_url\",\"__scope.version__\":\"1.0.0\",\"le\":\"+Inf\",\"histogram.attr_0\":\"1\",\"resource.attr_0\":\"value0\",\"scope.attr_0\":\"value0\"}",
		attrs:         map[string]string{"histogram.attr_0": "1", "le": "+Inf"},
		scopeAttrs:    map[string]string{"__scope.name__": "go.signoz.io/app/reader", "__scope.schema_url__": "scope.schema_url", "__scope.version__": "1.0.0", "scope.attr_0": "value0"},
		resourceAttrs: map[string]string{"resource.attr_0": "value0"},
	})

	for idx, ts := range expectedTs {
		currentTs := batch.ts[idx]

		assert.Equal(t, ts.env, currentTs.env)
		assert.Equal(t, ts.temporality, currentTs.temporality)
		assert.Equal(t, ts.metricName, currentTs.metricName)
		assert.Equal(t, ts.description, currentTs.description)
		assert.Equal(t, ts.unit, currentTs.unit)
		assert.Equal(t, ts.typ, currentTs.typ)
	}
}

func Test_prepareBatchHistogramWithNan(t *testing.T) {
	metrics := pmetricsgen.GenerateHistogramMetrics(1, 1, 1, 1, 1, 20, 20, 1, 0)
	exp, err := NewClickHouseExporter(
		WithLogger(zap.NewNop()),
		WithConfig(&Config{}),
		WithMeter(noop.NewMeterProvider().Meter(internalmetadata.ScopeName)),
	)
	require.NoError(t, err)
	batch := exp.prepareBatch(context.Background(), metrics)
	assert.Equal(t, 0, len(batch.samples))

}

func Test_prepareBatchSumWithNoRecordedValue(t *testing.T) {
	metrics := pmetricsgen.GenerateSumMetrics(1, 1, 1, 1, 1, 1, 0)
	exp, err := NewClickHouseExporter(
		WithLogger(zap.NewNop()),
		WithConfig(&Config{}),
		WithMeter(noop.NewMeterProvider().Meter(internalmetadata.ScopeName)),
	)
	require.NoError(t, err)
	batch := exp.prepareBatch(context.Background(), metrics)
	assert.NotNil(t, batch)
	expectedSamples := []sample{
		{
			env:         "",
			temporality: pmetric.AggregationTemporalityCumulative,
			metricName:  "system.cpu.time0",
			unixMilli:   1727286182000,
			value:       0,
			flags:       1,
		},
	}
	assert.Equal(t, len(expectedSamples), len(batch.samples))

	for idx, sample := range expectedSamples {
		curSample := batch.samples[idx]
		assert.Equal(t, sample.env, curSample.env)
		assert.Equal(t, sample.temporality, curSample.temporality)
		assert.Equal(t, sample.metricName, curSample.metricName)
		assert.Equal(t, sample.unixMilli, curSample.unixMilli)
		assert.Equal(t, sample.value, curSample.value)
		assert.Equal(t, sample.flags, curSample.flags)
	}

	expectedTs := []ts{
		{
			env:           "",
			temporality:   pmetric.AggregationTemporalityCumulative,
			metricName:    "system.cpu.time0",
			description:   "cpu time of the host",
			unit:          "s",
			typ:           pmetric.MetricTypeSum,
			isMonotonic:   true,
			unixMilli:     1727286182000,
			labels:        "{\"__name__\":\"system.cpu.time0\",\"__scope.name__\":\"go.signoz.io/app/reader\",\"__scope.schema_url__\":\"scope.schema_url\",\"__scope.version__\":\"1.0.0\",\"__temporality__\":\"Cumulative\",\"resource.attr_0\":\"value0\",\"scope.attr_0\":\"value0\",\"sum.attr_0\":\"1\"}",
			attrs:         map[string]string{"__temporality__": "Cumulative", "sum.attr_0": "1"},
			scopeAttrs:    map[string]string{"__scope.name__": "go.signoz.io/app/reader", "__scope.schema_url__": "scope.schema_url", "__scope.version__": "1.0.0", "scope.attr_0": "value0"},
			resourceAttrs: map[string]string{"resource.attr_0": "value0"},
		},
	}
	assert.Equal(t, len(expectedTs), len(batch.ts))

	for idx, ts := range expectedTs {
		currentTs := batch.ts[idx]

		assert.Equal(t, ts.env, currentTs.env)
		assert.Equal(t, ts.temporality, currentTs.temporality)
		assert.Equal(t, ts.metricName, currentTs.metricName)
		assert.Equal(t, ts.description, currentTs.description)
		assert.Equal(t, ts.unit, currentTs.unit)
		assert.Equal(t, ts.typ, currentTs.typ)
		assert.Equal(t, ts.isMonotonic, currentTs.isMonotonic)
		assert.Equal(t, ts.unixMilli, currentTs.unixMilli)
		assert.Equal(t, ts.labels, currentTs.labels)
		assert.Equal(t, ts.attrs, currentTs.attrs)
		assert.Equal(t, ts.scopeAttrs, currentTs.scopeAttrs)
		assert.Equal(t, ts.resourceAttrs, currentTs.resourceAttrs)
	}
}

func Test_prepareBatchSumWithNan(t *testing.T) {
	metrics := pmetricsgen.GenerateSumMetrics(1, 1, 1, 1, 1, 0, 1)
	exp, err := NewClickHouseExporter(
		WithLogger(zap.NewNop()),
		WithConfig(&Config{}),
		WithMeter(noop.NewMeterProvider().Meter(internalmetadata.ScopeName)),
	)
	require.NoError(t, err)
	batch := exp.prepareBatch(context.Background(), metrics)
	assert.Equal(t, 0, len(batch.samples))

}

func Test_prepareBatchSummaryWithNan(t *testing.T) {
	metrics := pmetricsgen.GenerateSummaryMetrics(1, 2, 1, 1, 1, 1, 2, 0)
	exp, err := NewClickHouseExporter(
		WithLogger(zap.NewNop()),
		WithConfig(&Config{}),
		WithMeter(noop.NewMeterProvider().Meter(internalmetadata.ScopeName)),
	)
	require.NoError(t, err)
	batch := exp.prepareBatch(context.Background(), metrics)
	assert.NotNil(t, batch)
	assert.Equal(t, 0, len(batch.samples))
}

func Test_prepareBatchSummaryWithNoRecordedValue(t *testing.T) {
	metrics := pmetricsgen.GenerateSummaryMetrics(1, 2, 1, 1, 1, 1, 0, 2)
	exp, err := NewClickHouseExporter(
		WithLogger(zap.NewNop()),
		WithConfig(&Config{}),
		WithMeter(noop.NewMeterProvider().Meter(internalmetadata.ScopeName)),
	)
	require.NoError(t, err)
	batch := exp.prepareBatch(context.Background(), metrics)
	assert.NotNil(t, batch)

	expectedSamples := []sample{
		{
			env:         "",
			temporality: pmetric.AggregationTemporalityCumulative,
			metricName:  "zk.duration0.count",
			unixMilli:   1727286182000,
			value:       0,
			flags:       1,
		},
		{
			env:         "",
			temporality: pmetric.AggregationTemporalityCumulative,
			metricName:  "zk.duration0.sum",
			unixMilli:   1727286182000,
			value:       0,
			flags:       1,
		},
		{
			env:         "",
			temporality: pmetric.AggregationTemporalityUnspecified,
			metricName:  "zk.duration0.quantile",
			unixMilli:   1727286182000,
			value:       0,
			flags:       1,
		},
		{
			env:         "",
			temporality: pmetric.AggregationTemporalityCumulative,
			metricName:  "zk.duration0.count",
			unixMilli:   1727286183000,
			value:       1,
			flags:       1,
		},
		{
			env:         "",
			temporality: pmetric.AggregationTemporalityCumulative,
			metricName:  "zk.duration0.sum",
			unixMilli:   1727286183000,
			value:       1,
			flags:       1,
		},
		{
			env:         "",
			temporality: pmetric.AggregationTemporalityUnspecified,
			metricName:  "zk.duration0.quantile",
			unixMilli:   1727286183000,
			value:       1,
			flags:       1,
		},
	}

	for idx, sample := range expectedSamples {
		curSample := batch.samples[idx]
		assert.Equal(t, sample.env, curSample.env)
		assert.Equal(t, sample.temporality, curSample.temporality)
		assert.Equal(t, sample.metricName, curSample.metricName)
		assert.Equal(t, sample.unixMilli, curSample.unixMilli)
		assert.Equal(t, sample.value, curSample.value)
		assert.Equal(t, sample.flags, curSample.flags)
	}
}

func Test_prepareBatchExponentialHistogramWithNoRecordedValue(t *testing.T) {
	metrics := pmetricsgen.GenerateExponentialHistogramMetrics(2, 1, 1, 1, 1, 22, 0, 1)
	exp, err := NewClickHouseExporter(
		WithEnableExpHist(true),
		WithLogger(zap.NewNop()),
		WithConfig(&Config{}),
		WithMeter(noop.NewMeterProvider().Meter(internalmetadata.ScopeName)),
	)
	require.NoError(t, err)
	batch := exp.prepareBatch(context.Background(), metrics)
	assert.NotNil(t, batch)

	expectedSamples := []sample{
		{
			env:         "",
			temporality: pmetric.AggregationTemporalityDelta,
			metricName:  "http.server.duration1.count",
			unixMilli:   1727286182000,
			value:       1,
			flags:       1,
		},
		{
			env:         "",
			temporality: pmetric.AggregationTemporalityDelta,
			metricName:  "http.server.duration1.sum",
			unixMilli:   1727286182000,
			value:       1,
			flags:       1,
		},
		{
			env:         "",
			temporality: pmetric.AggregationTemporalityUnspecified,
			metricName:  "http.server.duration1.min",
			unixMilli:   1727286182000,
			value:       0,
			flags:       1,
		},
		{
			env:         "",
			temporality: pmetric.AggregationTemporalityUnspecified,
			metricName:  "http.server.duration1.max",
			unixMilli:   1727286182000,
			value:       1,
			flags:       1,
		},
	}

	for idx, sample := range expectedSamples {
		curSample := batch.samples[idx]
		assert.Equal(t, sample.env, curSample.env)
		assert.Equal(t, sample.temporality, curSample.temporality)
		assert.Equal(t, sample.metricName, curSample.metricName)
		assert.Equal(t, sample.unixMilli, curSample.unixMilli)
		assert.Equal(t, sample.value, curSample.value)
		assert.Equal(t, sample.flags, curSample.flags)
	}

}

func Test_prepareBatchExponentialHistogramWithNan(t *testing.T) {
	metrics := pmetricsgen.GenerateExponentialHistogramMetrics(2, 1, 1, 1, 1, 22, 1, 0)
	exp, err := NewClickHouseExporter(
		WithEnableExpHist(true),
		WithLogger(zap.NewNop()),
		WithConfig(&Config{}),
		WithMeter(noop.NewMeterProvider().Meter(internalmetadata.ScopeName)),
	)
	require.NoError(t, err)
	batch := exp.prepareBatch(context.Background(), metrics)
	assert.NotNil(t, batch)
	assert.Equal(t, 0, len(batch.samples))
}

func Test_shutdown(t *testing.T) {
	conn, err := cmock.NewClickHouseNative(nil)
	if err != nil {
		log.Fatalf("an error '%s' was not expected when opening a stub database connection", err)
	}
	id := uuid.New()
	logger := zaptest.NewLogger(t)
	conn.MatchExpectationsInOrder(false)
	conn.ExpectPrepareBatch("INSERT INTO . (env, temporality, metric_name, fingerprint, unix_milli, value, flags, inserted_at_unix_milli) VALUES (?, ?, ?, ?, ?, ?, ?, ?)")                                                                                                         //samples query
	conn.ExpectPrepareBatch("INSERT INTO . (env, temporality, metric_name, description, unit, type, is_monotonic, fingerprint, unix_milli, labels, attrs, scope_attrs, resource_attrs, __normalized, inserted_at_unix_milli) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)") //time series query
	conn.ExpectPrepareBatch("INSERT INTO . (temporality, metric_name, description, unit, type, is_monotonic, attr_name, attr_type, attr_datatype, attr_string_value, first_reported_unix_milli, last_reported_unix_milli) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)")             //metadata query
	conn.ExpectExec("insert into signoz_metrics.distributed_usage values ($1, $2, $3, $4, $5)")                                                                                                                                                                                     // usage exporter query
	conn.ExpectClose()
	usageCollector := usage.NewUsageCollector(
		id,
		conn,
		usage.Options{
			ReportingInterval: 5 * time.Minute,
		},
		"signoz_metrics",
		UsageExporter, logger)
	chExporter, err := NewClickHouseExporter(
		WithConn(conn),
		WithUsageCollector(usageCollector),
		WithExporterID(id),
		WithEnableExpHist(true),
		WithLogger(logger),
		WithConfig(&Config{}),
		WithMeter(noop.NewMeterProvider().Meter(internalmetadata.ScopeName)),
	)
	if err != nil {
		log.Fatalf("an error '%s' was not expected when creating new exporter", err)
	}

	// Send one metric before shutdown
	metrics := pmetricsgen.GenerateGaugeMetrics(1, 1, 1, 1, 1, 0, 0)
	err = chExporter.PushMetrics(context.Background(), metrics)
	if err != nil {
		t.Fatalf("unexpected error pushing metrics: %v", err)
	}

	wg := new(sync.WaitGroup)
	err = chExporter.Shutdown(context.Background())
	if err != nil {
		log.Fatalf("an error '%s' was not expected when shutting down exporter", err)
	}
	errChan := make(chan error, 5)
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errChan <- chExporter.PushMetrics(context.Background(), pmetric.NewMetrics())
		}()
	}
	wg.Wait()
	close(errChan)
	for ok := range errChan {
		assert.Error(t, ok)
	}
}

func newTimeBucketedSetExporter(t *testing.T, opts ...ExporterOption) *clickhouseMetricsExporter {
	t.Helper()
	cfg := &Config{MetadataWriteSampleRatio: 1}
	cfg.TimeBucketedSet.MaxBucketSize = 32 << 20
	cfg.TimeBucketedSet.PreWriteWindow = 15 * time.Minute
	exp, err := NewClickHouseExporter(append([]ExporterOption{
		WithLogger(zap.NewNop()),
		WithConfig(cfg),
		WithMeter(noop.NewMeterProvider().Meter(internalmetadata.ScopeName)),
		WithSettings(exportertest.NewNopSettings(internalmetadata.Type)),
	}, opts...)...)
	require.NoError(t, err)
	return exp
}

func Test_writeBatchMarksSeriesOnlyAfterSend(t *testing.T) {
	testCases := []struct {
		name                string
		sendErr             error
		wantTsOnSecondBatch int
	}{
		{name: "SendSucceeds_SecondBatchSkipsAppliedSeries", wantTsOnSecondBatch: 0},
		{name: "SendFails_SecondBatchReplansSeries", sendErr: errors.New("send failed"), wantTsOnSecondBatch: 1},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			conn, err := cmock.NewClickHouseNative(nil)
			require.NoError(t, err)
			conn.MatchExpectationsInOrder(false)
			conn.ExpectPrepareBatch(fmt.Sprintf(samplesSQLTmpl, "", ""))
			timeSeriesBatch := conn.ExpectPrepareBatch(fmt.Sprintf(timeSeriesSQLTmpl, "", ""))
			if testCase.sendErr != nil {
				timeSeriesBatch.ExpectSend().WillReturnError(testCase.sendErr)
			}
			conn.ExpectPrepareBatch(fmt.Sprintf(metadataSQLTmpl, "", ""))

			exp := newTimeBucketedSetExporter(t, WithConn(conn))

			metrics := pmetricsgen.GenerateGaugeMetrics(1, 1, 1, 1, 1, 0, 0)
			first := exp.prepareBatch(context.Background(), metrics)
			require.Len(t, first.ts, 1)
			assert.True(t, first.ts[0].writeCurrent)

			err = exp.writeBatch(context.Background(), first)
			if testCase.sendErr != nil {
				require.ErrorIs(t, err, testCase.sendErr)
			} else {
				require.NoError(t, err)
			}

			second := exp.prepareBatch(context.Background(), metrics)
			assert.Equal(t, 1, len(second.samples))
			assert.Equal(t, testCase.wantTsOnSecondBatch, len(second.ts))
		})
	}
}

// appendRecorder is a connection whose batches keep the rows appended to them;
// cmock drops the arguments of Append.
type appendRecorder struct {
	clickhouse.Conn
	rows [][]any
}

func (r *appendRecorder) PrepareBatch(context.Context, string, ...driver.PrepareBatchOption) (driver.Batch, error) {
	return recordedBatch{recorder: r}, nil
}

type recordedBatch struct {
	driver.Batch
	recorder *appendRecorder
}

func (b recordedBatch) Append(row ...any) error {
	b.recorder.rows = append(b.recorder.rows, row)
	return nil
}

func (b recordedBatch) Send() error { return nil }

func (b recordedBatch) Close() error { return nil }

func Test_writeBatchPreWritesNextHour(t *testing.T) {
	bucketStart := time.Date(2026, 9, 22, 10, 0, 0, 0, time.UTC).UnixMilli()
	nextBucketStart := bucketStart + time.Hour.Milliseconds()

	pointAttrs := pcommon.NewMap()
	pointAttrs.PutStr("host", "a")
	point := pkgfingerprint.NewFingerprint(pkgfingerprint.PointFingerprintType, 0, pointAttrs, map[string]string{"__temporality__": "Unspecified"})

	testCases := []struct {
		name string
		// one batch of one series at each time; wantUnixMilli is what the last batch appends
		batches       []time.Duration
		wantUnixMilli []int64
	}{
		{name: "FirstSeenInPreWriteWindow_CurrentHour", batches: []time.Duration{50 * time.Minute}, wantUnixMilli: []int64{bucketStart}},
		{name: "SeenInPreWriteWindow_NextHour", batches: []time.Duration{50 * time.Minute, time.Hour - time.Millisecond}, wantUnixMilli: []int64{nextBucketStart}},
		{name: "PreWritten_InPreWriteWindow_NoRow", batches: []time.Duration{50 * time.Minute, time.Hour - time.Millisecond, time.Hour - time.Millisecond}},
		{name: "PreWritten_NextHour_NoRow", batches: []time.Duration{50 * time.Minute, time.Hour - time.Millisecond, time.Hour + time.Minute}},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			conn := &appendRecorder{}
			exp := newTimeBucketedSetExporter(t, WithConn(conn))
			for _, at := range testCase.batches {
				b := newBatch(zap.NewNop(), exp.timeSeriesTimeBucketedSet, 0, 0, 0)
				b.nowMilli = bucketStart + at.Milliseconds()
				b.planTimeSeries(ts{metricName: "http.requests", fingerprint: 42, unixMilli: b.nowMilli}, point, map[string]string{"__scope.name__": "test"}, map[string]string{"service.name": "svc"}, nil)

				conn.rows = nil
				require.NoError(t, exp.writeBatch(context.Background(), b))
			}

			var gotUnixMilli []int64
			for _, row := range conn.rows {
				// unix_milli is the ninth column of timeSeriesSQLTmpl
				gotUnixMilli = append(gotUnixMilli, row[8].(int64))
			}
			assert.Equal(t, testCase.wantUnixMilli, gotUnixMilli)
		})
	}
}

func Test_prepareBatchEnvFromBothEnvironmentNames(t *testing.T) {
	testCases := []struct {
		name          string
		resourceAttrs map[string]any
		wantEnv       string
	}{
		{
			name:          "OldName",
			resourceAttrs: map[string]any{"deployment.environment": "staging"},
			wantEnv:       "staging",
		},
		{
			name:          "CurrentName",
			resourceAttrs: map[string]any{"deployment.environment.name": "production"},
			wantEnv:       "production",
		},
		{
			name:          "BothNames_CurrentName",
			resourceAttrs: map[string]any{"deployment.environment": "legacy", "deployment.environment.name": "canary"},
			wantEnv:       "canary",
		},
		{
			name:          "EmptyCurrentName_OldName",
			resourceAttrs: map[string]any{"deployment.environment": "qa", "deployment.environment.name": ""},
			wantEnv:       "qa",
		},
		{
			name:          "NoEnvironmentName_Empty",
			resourceAttrs: map[string]any{"service.name": "cart"},
			wantEnv:       "",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			metrics := pmetricsgen.GenerateGaugeMetrics(1, 1, 1, 1, 1, 0, 0)
			require.NoError(t, metrics.ResourceMetrics().At(0).Resource().Attributes().FromRaw(testCase.resourceAttrs))
			exp, err := NewClickHouseExporter(
				WithLogger(zap.NewNop()),
				WithConfig(&Config{}),
				WithMeter(noop.NewMeterProvider().Meter(internalmetadata.ScopeName)),
			)
			require.NoError(t, err)

			batch := exp.prepareBatch(context.Background(), metrics)

			require.Len(t, batch.samples, 1)
			require.Len(t, batch.ts, 1)
			assert.Equal(t, testCase.wantEnv, batch.samples[0].env)
			assert.Equal(t, testCase.wantEnv, batch.ts[0].env)
		})
	}
}

// changesRecorder keeps the rows appended to the changes table, and fails their send with sendErr.
type changesRecorder struct {
	clickhouse.Conn
	rows    [][]any
	sendErr error
}

func (r *changesRecorder) PrepareBatch(_ context.Context, query string, _ ...driver.PrepareBatchOption) (driver.Batch, error) {
	if !strings.Contains(query, "distributed_changes") {
		return recordedBatch{recorder: &appendRecorder{}}, nil
	}

	return changesBatch{recorder: r}, nil
}

func (r *changesRecorder) Close() error { return nil }

type changesBatch struct {
	driver.Batch
	recorder *changesRecorder
}

func (b changesBatch) Append(row ...any) error {
	b.recorder.rows = append(b.recorder.rows, row)
	return nil
}

func (b changesBatch) Send() error { return b.recorder.sendErr }

func (b changesBatch) Close() error { return nil }

func Test_PushMetricsChanges(t *testing.T) {
	type metricFixture struct {
		name          string
		typ           pmetric.MetricType
		dataPointAges []time.Duration
	}

	type resourceFixture struct {
		attributes map[string]string
		metrics    []metricFixture
	}

	type changesRow struct {
		age      time.Duration
		metadata map[string]string
	}

	testCases := []struct {
		name             string
		changesDisabled  bool
		changesSendError error
		resources        []resourceFixture
		expectedRows     []changesRow
	}{
		{
			name: "ServiceVersion_MetricWithEarliestDataPointIsEvidence",
			resources: []resourceFixture{{
				attributes: map[string]string{"service.name": "checkout", "service.version": "1.4.2"},
				metrics: []metricFixture{
					{name: "process.cpu.time", typ: pmetric.MetricTypeSum, dataPointAges: []time.Duration{time.Minute}},
					{name: "http.server.active_requests", typ: pmetric.MetricTypeGauge, dataPointAges: []time.Duration{2 * time.Minute, 4 * time.Minute}},
					{name: "jvm.memory.used", typ: pmetric.MetricTypeGauge, dataPointAges: []time.Duration{3 * time.Minute}},
				},
			}},
			expectedRows: []changesRow{
				{age: 4 * time.Minute, metadata: map[string]string{"service_attribute": "service.name", "version_attribute": "service.version", "metric_name": "http.server.active_requests"}},
			},
		},
		{
			name: "Histogram_CountMetricIsEvidence",
			resources: []resourceFixture{{
				attributes: map[string]string{"service.name": "cart", "service.version": "2.0.0"},
				metrics:    []metricFixture{{name: "http.server.request.duration", typ: pmetric.MetricTypeHistogram, dataPointAges: []time.Duration{2 * time.Minute}}},
			}},
			expectedRows: []changesRow{
				{age: 2 * time.Minute, metadata: map[string]string{"service_attribute": "service.name", "version_attribute": "service.version", "metric_name": "http.server.request.duration.count"}},
			},
		},
		{
			name: "Summary_CountMetricIsEvidence",
			resources: []resourceFixture{{
				attributes: map[string]string{"service.name": "ledger", "service.version": "v7"},
				metrics:    []metricFixture{{name: "rpc.latency", typ: pmetric.MetricTypeSummary, dataPointAges: []time.Duration{5 * time.Minute}}},
			}},
			expectedRows: []changesRow{
				{age: 5 * time.Minute, metadata: map[string]string{"service_attribute": "service.name", "version_attribute": "service.version", "metric_name": "rpc.latency.count"}},
			},
		},
		{
			name: "MetricWithoutDataPoints_NotEvidence",
			resources: []resourceFixture{{
				attributes: map[string]string{"service.name": "search", "service.version": "3.1.0"},
				metrics: []metricFixture{
					{name: "queue.empty", typ: pmetric.MetricTypeGauge},
					{name: "queue.depth", typ: pmetric.MetricTypeGauge, dataPointAges: []time.Duration{time.Minute}},
				},
			}},
			expectedRows: []changesRow{
				{age: time.Minute, metadata: map[string]string{"service_attribute": "service.name", "version_attribute": "service.version", "metric_name": "queue.depth"}},
			},
		},
		{
			name: "TwoResources_EachHasItsOwnEvidence",
			resources: []resourceFixture{
				{
					attributes: map[string]string{"service.name": "billing", "service.version": "0.9.1"},
					metrics:    []metricFixture{{name: "invoices.created", typ: pmetric.MetricTypeSum, dataPointAges: []time.Duration{6 * time.Minute}}},
				},
				{
					attributes: map[string]string{"service.name": "unversioned"},
					metrics:    []metricFixture{{name: "cache.hits", typ: pmetric.MetricTypeSum, dataPointAges: []time.Duration{7 * time.Minute}}},
				},
				{
					attributes: map[string]string{"service.name": "gateway", "service.version": "5.2.0"},
					metrics:    []metricFixture{{name: "connections.open", typ: pmetric.MetricTypeGauge, dataPointAges: []time.Duration{2 * time.Minute}}},
				},
			},
			expectedRows: []changesRow{
				{age: 6 * time.Minute, metadata: map[string]string{"service_attribute": "service.name", "version_attribute": "service.version", "metric_name": "invoices.created"}},
				{age: 2 * time.Minute, metadata: map[string]string{"service_attribute": "service.name", "version_attribute": "service.version", "metric_name": "connections.open"}},
			},
		},
		{
			name: "RedisVersion_ServerAddress_Row",
			resources: []resourceFixture{{
				attributes: map[string]string{"redis.version": "7.2.4", "server.address": "cache-1.internal"},
				metrics:    []metricFixture{{name: "redis.clients.connected", typ: pmetric.MetricTypeGauge, dataPointAges: []time.Duration{time.Minute}}},
			}},
			expectedRows: []changesRow{
				{age: time.Minute, metadata: map[string]string{"service_attribute": "server.address", "version_attribute": "redis.version", "metric_name": "redis.clients.connected"}},
			},
		},
		{
			name: "RedisVersion_NoName_NoRow",
			resources: []resourceFixture{{
				attributes: map[string]string{"redis.version": "6.2.14"},
				metrics:    []metricFixture{{name: "redis.memory.used", typ: pmetric.MetricTypeGauge, dataPointAges: []time.Duration{time.Minute}}},
			}},
		},
		{
			name: "NoVersion_NoRow",
			resources: []resourceFixture{{
				attributes: map[string]string{"service.name": "inventory"},
				metrics:    []metricFixture{{name: "stock.level", typ: pmetric.MetricTypeGauge, dataPointAges: []time.Duration{time.Minute}}},
			}},
		},
		{
			name:            "Disabled_ServiceVersion_NoRow",
			changesDisabled: true,
			resources: []resourceFixture{{
				attributes: map[string]string{"service.name": "payments", "service.version": "8.0.3"},
				metrics:    []metricFixture{{name: "payments.settled", typ: pmetric.MetricTypeSum, dataPointAges: []time.Duration{time.Minute}}},
			}},
		},
		{
			name:             "ChangesInsertFails_PushSucceeds",
			changesSendError: errors.New("changes table is not reachable"),
			resources: []resourceFixture{{
				attributes: map[string]string{"service.name": "notifier", "service.version": "4.4.0"},
				metrics:    []metricFixture{{name: "emails.sent", typ: pmetric.MetricTypeSum, dataPointAges: []time.Duration{3 * time.Minute}}},
			}},
			expectedRows: []changesRow{
				{age: 3 * time.Minute, metadata: map[string]string{"service_attribute": "service.name", "version_attribute": "service.version", "metric_name": "emails.sent"}},
			},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			recorder := &changesRecorder{sendErr: testCase.changesSendError}
			opts := []ExporterOption{WithConn(recorder)}
			core, warnings := observer.New(zap.WarnLevel)
			if !testCase.changesDisabled {
				writer, err := changes.NewWriter(changes.DefaultConfig(), changes.Settings{
					Signal:     pipeline.SignalMetrics,
					Conn:       recorder,
					Logger:     zap.New(core),
					Telemetry:  componenttest.NewNopTelemetrySettings(),
					ExporterID: "signozclickhousemetrics",
				})
				require.NoError(t, err)
				opts = append(opts, WithChangesWriter(writer))
			}

			exp := newTimeBucketedSetExporter(t, opts...)

			now := time.Now()
			metrics := pmetric.NewMetrics()
			for _, resource := range testCase.resources {
				resourceMetrics := metrics.ResourceMetrics().AppendEmpty()
				for key, value := range resource.attributes {
					resourceMetrics.Resource().Attributes().PutStr(key, value)
				}

				scopeMetrics := resourceMetrics.ScopeMetrics().AppendEmpty()
				for _, fixture := range resource.metrics {
					metric := scopeMetrics.Metrics().AppendEmpty()
					metric.SetName(fixture.name)
					switch fixture.typ {
					case pmetric.MetricTypeGauge:
						metric.SetEmptyGauge()
					case pmetric.MetricTypeSum:
						metric.SetEmptySum().SetAggregationTemporality(pmetric.AggregationTemporalityCumulative)
					case pmetric.MetricTypeHistogram:
						metric.SetEmptyHistogram().SetAggregationTemporality(pmetric.AggregationTemporalityCumulative)
					case pmetric.MetricTypeSummary:
						metric.SetEmptySummary()
					}

					for _, age := range fixture.dataPointAges {
						timestamp := pcommon.NewTimestampFromTime(now.Add(-age))
						switch fixture.typ {
						case pmetric.MetricTypeGauge:
							dataPoint := metric.Gauge().DataPoints().AppendEmpty()
							dataPoint.SetTimestamp(timestamp)
							dataPoint.SetDoubleValue(1)
						case pmetric.MetricTypeSum:
							dataPoint := metric.Sum().DataPoints().AppendEmpty()
							dataPoint.SetTimestamp(timestamp)
							dataPoint.SetDoubleValue(1)
						case pmetric.MetricTypeHistogram:
							dataPoint := metric.Histogram().DataPoints().AppendEmpty()
							dataPoint.SetTimestamp(timestamp)
							dataPoint.SetCount(1)
							dataPoint.SetSum(1)
						case pmetric.MetricTypeSummary:
							dataPoint := metric.Summary().DataPoints().AppendEmpty()
							dataPoint.SetTimestamp(timestamp)
							dataPoint.SetCount(1)
							dataPoint.SetSum(1)
						}
					}
				}
			}

			require.NoError(t, exp.PushMetrics(context.Background(), metrics))
			require.NoError(t, exp.Shutdown(context.Background()))

			rows := make([]changesRow, 0, len(recorder.rows))
			for _, row := range recorder.rows {
				require.Len(t, row, 9)
				metadata := row[8].([]any)
				require.Len(t, metadata, 2)
				require.Equal(t, row[6], metadata[0])
				require.Equal(t, row[6], row[7])
				require.Equal(t, "metrics", row[1])
				require.Equal(t, changes.SourceDetected, row[3])
				rows = append(rows, changesRow{
					age:      now.Sub(time.UnixMilli(int64(row[6].(uint64)))).Truncate(time.Minute),
					metadata: metadata[1].(map[string]string),
				})
			}

			require.ElementsMatch(t, testCase.expectedRows, rows)
			require.Equal(t, testCase.changesSendError != nil, len(warnings.FilterMessage("failed to insert changes").All()) == 1)
		})
	}
}
