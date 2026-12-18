package signozmeterconnector

import (
	"context"
	"testing"
	"time"

	"github.com/SigNoz/signoz-otel-collector/connectors/signozmeterconnector/internal/metadata"
	"github.com/SigNoz/signoz-otel-collector/pkg/metricreductionrule"
	"github.com/SigNoz/signoz-otel-collector/pkg/pdatagen/plogsgen"
	"github.com/SigNoz/signoz-otel-collector/pkg/pdatagen/pmetricsgen"
	"github.com/SigNoz/signoz-otel-collector/pkg/pdatagen/ptracesgen"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/connector/connectortest"
	"go.opentelemetry.io/collector/consumer/consumertest"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/pdata/xpdata/xhash"
	"go.uber.org/zap/zaptest"
)

func TestTracesToMetrics(t *testing.T) {
	testCases := []struct {
		name string
		cfg  *Config
	}{
		{
			name: "custom_dimensions",
			cfg: &Config{
				Dimensions: []Dimension{
					{
						Name: "resource.0",
					},
				},
				MetricsFlushInterval: time.Millisecond,
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			require.NoError(t, tc.cfg.Validate())
			factory := NewFactory()
			sink := &consumertest.MetricsSink{}
			conn, err := factory.CreateTracesToMetrics(context.Background(),
				connectortest.NewNopSettings(metadata.Type), tc.cfg, sink)
			require.NoError(t, err)
			require.NotNil(t, conn)
			assert.False(t, conn.Capabilities().MutatesData)

			require.NoError(t, conn.Start(context.Background(), componenttest.NewNopHost()))
			defer func() {
				assert.NoError(t, conn.Shutdown(context.Background()))
			}()

			testSpans := ptracesgen.Generate(ptracesgen.WithSpanCount(10), ptracesgen.WithResourceAttributeStringValue("unknown_service"))
			assert.NoError(t, conn.ConsumeTraces(context.Background(), testSpans))

			// Wait for the metrics to be flushed based on the MetricsFlushInterval
			// only 2 metrics for span size and span count will be exported
			assert.Eventually(t, func() bool { return sink.DataPointCount() == 2 }, time.Second, tc.cfg.MetricsFlushInterval)

		})
	}
}

// testSource is the signozmetricreductionrules extension with fixed rules.
type testSource struct {
	component.StartFunc
	component.ShutdownFunc
	rules metricreductionrule.RuleSet
}

func (testSource) Enabled() bool {
	return true
}

func (s testSource) Current() metricreductionrule.RuleSet {
	return s.rules
}

var rulesID = component.MustNewID("signozmetricreductionrules")

// testHost serves these extensions; componenttest.NewNopHost has none.
type testHost map[component.ID]component.Component

func (h testHost) GetExtensions() map[component.ID]component.Component {
	return h
}

func TestMetricsToMetrics(t *testing.T) {
	testCases := []struct {
		name             string
		cfg              *Config
		host             component.Host
		expectedIngested int64
		expectedCount    int64
	}{
		{
			name: "custom_dimensions",
			cfg: &Config{
				Dimensions: []Dimension{
					{
						Name: "resource.attr_0",
					},
				},
				MetricsFlushInterval: time.Millisecond,
			},
			host: componenttest.NewNopHost(),
			// 10 metrics * 10 data points = 100
			expectedIngested: 100,
			// no extension, nothing routed = 100
			expectedCount: 100,
		},
		{
			name: "ExtensionEnabled_WithRule_RoutedExcluded",
			cfg: &Config{
				Dimensions:           []Dimension{{Name: "resource.attr_0"}},
				MetricsFlushInterval: time.Millisecond,
				Rules:                &metricreductionrule.Config{Extension: rulesID},
			},
			host: testHost{rulesID: testSource{rules: metricreductionrule.RuleSet{
				"system.memory.usage0": metricreductionrule.NewReductionRule(map[string]struct{}{"pod": {}}, false, 0),
			}}},
			// 10 metrics * 10 data points = 100
			expectedIngested: 100,
			// 100 - 1 ruled metric * 10 data points (10) = 90
			expectedCount: 90,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			require.NoError(t, tc.cfg.Validate())
			factory := NewFactory()
			sink := &consumertest.MetricsSink{}
			conn, err := factory.CreateMetricsToMetrics(context.Background(),
				connectortest.NewNopSettings(metadata.Type), tc.cfg, sink)
			require.NoError(t, err)
			require.NotNil(t, conn)
			assert.False(t, conn.Capabilities().MutatesData)

			require.NoError(t, conn.Start(context.Background(), tc.host))
			defer func() {
				assert.NoError(t, conn.Shutdown(context.Background()))
			}()

			testMetrics := pmetricsgen.Generate(pmetricsgen.WithCount(pmetricsgen.Count{
				GaugeMetricsCount:   10,
				GaugeDataPointCount: 10,
			},
			), pmetricsgen.WithResourceAttributeStringValue("unknown_service"))
			assert.NoError(t, conn.ConsumeMetrics(context.Background(), testMetrics))

			// Wait for the metrics to be flushed based on the MetricsFlushInterval
			// only 3 metrics for data point count, size and ingested count will be exported
			require.Eventually(t, func() bool { return sink.DataPointCount() == 3 }, time.Second, tc.cfg.MetricsFlushInterval)

			values := map[string]int64{}
			for _, md := range sink.AllMetrics() {
				for i := 0; i < md.ResourceMetrics().Len(); i++ {
					metrics := md.ResourceMetrics().At(i).ScopeMetrics().At(0).Metrics()
					for j := 0; j < metrics.Len(); j++ {
						values[metrics.At(j).Name()] = metrics.At(j).Sum().DataPoints().At(0).IntValue()
					}
				}
			}
			assert.Equal(t, tc.expectedIngested, values[metricNameMetricsDataPointsIngestedCount])
			assert.Equal(t, tc.expectedCount, values[metricNameMetricsDataPointsCount])

		})
	}
}

func TestLogsToMetrics(t *testing.T) {
	testCases := []struct {
		name string
		cfg  *Config
	}{
		{
			name: "custom_dimensions",
			cfg: &Config{
				Dimensions: []Dimension{
					{
						Name: "resource.0",
					},
				},
				MetricsFlushInterval: time.Millisecond,
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			require.NoError(t, tc.cfg.Validate())
			factory := NewFactory()
			sink := &consumertest.MetricsSink{}
			conn, err := factory.CreateLogsToMetrics(context.Background(),
				connectortest.NewNopSettings(metadata.Type), tc.cfg, sink)
			require.NoError(t, err)
			require.NotNil(t, conn)
			assert.False(t, conn.Capabilities().MutatesData)

			require.NoError(t, conn.Start(context.Background(), componenttest.NewNopHost()))
			defer func() {
				assert.NoError(t, conn.Shutdown(context.Background()))
			}()

			testSpans := plogsgen.Generate()
			assert.NoError(t, conn.ConsumeLogs(context.Background(), testSpans))

			// Wait for the metrics to be flushed based on the MetricsFlushInterval
			// only 2 metrics for span size and span count will be exported
			assert.Eventually(t, func() bool { return sink.DataPointCount() == 2 }, time.Second, tc.cfg.MetricsFlushInterval)

		})
	}
}

func TestBuildDimensionsMapFromResourceAttributes(t *testing.T) {
	testCases := []struct {
		Name               string
		Dimensions         []Dimension
		ResourceAttributes map[string]any
		expected           map[string]any
	}{
		{
			Name:               "missing_dimensions",
			Dimensions:         []Dimension{{Name: "service.name"}, {Name: "deployment.environment"}},
			ResourceAttributes: map[string]any{"k8s.deployment.name": "my_deployment"},
			expected:           map[string]any{},
		},
		{
			Name:               "partial_missing_dimensions",
			Dimensions:         []Dimension{{Name: "service.name"}, {Name: "deployment.environment"}},
			ResourceAttributes: map[string]any{"deployment.environment": "my_dev_deployment"},
			expected:           map[string]any{"deployment.environment": "my_dev_deployment", "deployment.environment.name": "my_dev_deployment"},
		},
		{
			Name:               "all_missing_dimensions",
			Dimensions:         []Dimension{{Name: "service.name"}, {Name: "deployment.environment"}},
			ResourceAttributes: map[string]any{"service.name": "my_dev_service", "deployment.environment": "my_dev_deployment"},
			expected:           map[string]any{"service.name": "my_dev_service", "deployment.environment": "my_dev_deployment", "deployment.environment.name": "my_dev_deployment"},
		},
	}

	for _, tc := range testCases {
		connector, err := newConnector(zaptest.NewLogger(t), connectortest.NewNopSettings(typ), &Config{Dimensions: tc.Dimensions, MetricsFlushInterval: time.Second})
		require.NoError(t, err)

		expectedDimensionsMap := pcommon.NewMap()
		err = expectedDimensionsMap.FromRaw(tc.expected)
		require.NoError(t, err)

		resourceAttrMap := pcommon.NewMap()
		err = resourceAttrMap.FromRaw(tc.ResourceAttributes)
		require.NoError(t, err)

		dimensionsMap := connector.buildDimensionsMapFromResourceAttributes(resourceAttrMap)
		equal := dimensionsMap.Equal(expectedDimensionsMap)
		assert.True(t, equal)
	}
}

func TestBuildDimensionsMapFromResourceAttributesWritesEachNameOfAFamily(t *testing.T) {
	testCases := []struct {
		name               string
		dimensions         []Dimension
		resourceAttributes map[string]any
		want               map[string]any
	}{
		{
			name:               "OldName_BothLabels",
			dimensions:         []Dimension{{Name: "deployment.environment"}},
			resourceAttributes: map[string]any{"deployment.environment": "staging"},
			want:               map[string]any{"deployment.environment": "staging", "deployment.environment.name": "staging"},
		},
		{
			name:               "CurrentName_BothLabels",
			dimensions:         []Dimension{{Name: "deployment.environment"}},
			resourceAttributes: map[string]any{"deployment.environment.name": "production"},
			want:               map[string]any{"deployment.environment": "production", "deployment.environment.name": "production"},
		},
		{
			name:               "BothNames_CurrentValue",
			dimensions:         []Dimension{{Name: "deployment.environment"}},
			resourceAttributes: map[string]any{"deployment.environment": "qa", "deployment.environment.name": "canary"},
			want:               map[string]any{"deployment.environment": "canary", "deployment.environment.name": "canary"},
		},
		{
			name:               "EmptyCurrentName_OldValue",
			dimensions:         []Dimension{{Name: "deployment.environment"}},
			resourceAttributes: map[string]any{"deployment.environment": "dev", "deployment.environment.name": ""},
			want:               map[string]any{"deployment.environment": "dev", "deployment.environment.name": "dev"},
		},
		{
			name:               "CurrentNameConfigured_BothLabels",
			dimensions:         []Dimension{{Name: "deployment.environment.name"}},
			resourceAttributes: map[string]any{"deployment.environment": "preview"},
			want:               map[string]any{"deployment.environment": "preview", "deployment.environment.name": "preview"},
		},
		{
			name:               "BothNamesConfigured_BothLabels",
			dimensions:         []Dimension{{Name: "deployment.environment"}, {Name: "deployment.environment.name"}},
			resourceAttributes: map[string]any{"deployment.environment.name": "sandbox"},
			want:               map[string]any{"deployment.environment": "sandbox", "deployment.environment.name": "sandbox"},
		},
		{
			name:               "NoEnvironmentName_NoLabel",
			dimensions:         []Dimension{{Name: "service.name"}, {Name: "deployment.environment"}},
			resourceAttributes: map[string]any{"service.name": "cart"},
			want:               map[string]any{"service.name": "cart"},
		},
		{
			name:               "NameWithNoFamily_OneLabel",
			dimensions:         []Dimension{{Name: "host.name"}},
			resourceAttributes: map[string]any{"host.name": "node-7", "host.id": "i-0f3"},
			want:               map[string]any{"host.name": "node-7"},
		},
		{
			name:               "IntegerValue_Text",
			dimensions:         []Dimension{{Name: "service.instance.id"}},
			resourceAttributes: map[string]any{"service.instance.id": 42},
			want:               map[string]any{"service.instance.id": "42"},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			connector, err := newConnector(zaptest.NewLogger(t), connectortest.NewNopSettings(typ), &Config{Dimensions: testCase.dimensions, MetricsFlushInterval: time.Second})
			require.NoError(t, err)
			resourceAttributes := pcommon.NewMap()
			require.NoError(t, resourceAttributes.FromRaw(testCase.resourceAttributes))

			dimensions := connector.buildDimensionsMapFromResourceAttributes(resourceAttributes)

			assert.Equal(t, testCase.want, dimensions.AsRaw())
		})
	}
}

func TestAggregateMeterMetricsFromTraces(t *testing.T) {
	connector, err := newConnector(zaptest.NewLogger(t), connectortest.NewNopSettings(typ), &Config{Dimensions: []Dimension{{Name: "resource.0"}}, MetricsFlushInterval: time.Second})
	require.NoError(t, err)

	testSpans := ptracesgen.Generate(ptracesgen.WithSpanCount(10), ptracesgen.WithResourceAttributeStringValue("unknown_service"))
	connector.aggregateMeterMetricsFromTraces(testSpans)

	m := pcommon.NewMap()
	m.PutStr("resource.0", "unknown_service")
	expectedData := map[[16]byte]*meterMetric{
		xhash.MapHash(m): {
			spanCount: 10,
			spanSize:  4150,
			attrs:     m,
		},
	}

	assert.Equal(t, expectedData, connector.aggregatedMeterMetrics.meterMetrics)
}

func TestAggregateMeterMetricsFromMultiTraces(t *testing.T) {
	connector, err := newConnector(zaptest.NewLogger(t), connectortest.NewNopSettings(typ), &Config{Dimensions: []Dimension{{Name: "resource.0"}}, MetricsFlushInterval: time.Second})
	require.NoError(t, err)

	testSpans := ptracesgen.Generate(ptracesgen.WithSpanCount(10), ptracesgen.WithResourceAttributeStringValue("unknown_service"))
	connector.aggregateMeterMetricsFromTraces(testSpans)
	connector.aggregateMeterMetricsFromTraces(testSpans)
	connector.aggregateMeterMetricsFromTraces(testSpans)

	m := pcommon.NewMap()
	m.PutStr("resource.0", "unknown_service")
	expectedData := map[[16]byte]*meterMetric{
		xhash.MapHash(m): {
			spanCount: 30,
			spanSize:  12450,
			attrs:     m,
		},
	}

	assert.Equal(t, expectedData, connector.aggregatedMeterMetrics.meterMetrics)
}

func TestAggregateMeterMetricsFromMetrics(t *testing.T) {
	connector, err := newConnector(zaptest.NewLogger(t), connectortest.NewNopSettings(typ), &Config{Dimensions: []Dimension{{Name: "resource.attr_0"}}, MetricsFlushInterval: time.Second})
	require.NoError(t, err)

	testMetrics := pmetricsgen.Generate(pmetricsgen.WithCount(pmetricsgen.Count{
		GaugeMetricsCount:   10,
		GaugeDataPointCount: 10,
	}), pmetricsgen.WithResourceAttributeStringValue("unknown_service"))
	connector.aggregateMeterMetricsFromMetrics(testMetrics)

	m := pcommon.NewMap()
	m.PutStr("resource.attr_0", "unknown_service0")
	expectedData := map[[16]byte]*meterMetric{
		xhash.MapHash(m): {
			metricDataPointCount:         100,
			metricDataPointIngestedCount: 100,
			metricDataPointSize:          0,
			attrs:                        m,
		},
	}

	assert.Equal(t, expectedData, connector.aggregatedMeterMetrics.meterMetrics)
}

func TestAggregateMeterMetricsFromMultiMetrics(t *testing.T) {
	connector, err := newConnector(zaptest.NewLogger(t), connectortest.NewNopSettings(typ), &Config{Dimensions: []Dimension{{Name: "resource.attr_0"}}, MetricsFlushInterval: time.Second})
	require.NoError(t, err)

	testMetrics := pmetricsgen.Generate(pmetricsgen.WithCount(pmetricsgen.Count{
		GaugeMetricsCount:   10,
		GaugeDataPointCount: 10,
	}), pmetricsgen.WithResourceAttributeStringValue("unknown_service"))
	connector.aggregateMeterMetricsFromMetrics(testMetrics)
	connector.aggregateMeterMetricsFromMetrics(testMetrics)
	connector.aggregateMeterMetricsFromMetrics(testMetrics)

	m := pcommon.NewMap()
	m.PutStr("resource.attr_0", "unknown_service0")
	expectedData := map[[16]byte]*meterMetric{
		xhash.MapHash(m): {
			metricDataPointCount:         300,
			metricDataPointIngestedCount: 300,
			metricDataPointSize:          0,
			attrs:                        m,
		},
	}

	assert.Equal(t, expectedData, connector.aggregatedMeterMetrics.meterMetrics)
}

func TestAggregateMeterMetricsFromLogs(t *testing.T) {
	connector, err := newConnector(zaptest.NewLogger(t), connectortest.NewNopSettings(typ), &Config{Dimensions: []Dimension{{Name: "resource.0"}}, MetricsFlushInterval: time.Second})
	require.NoError(t, err)

	testLogs := plogsgen.Generate(plogsgen.WithLogRecordCount(10), plogsgen.WithResourceAttributeStringValue("unknown_service"))
	connector.aggregateMeterMetricsFromLogs(testLogs)

	m := pcommon.NewMap()
	m.PutStr("resource.0", "unknown_service")
	expectedData := map[[16]byte]*meterMetric{
		xhash.MapHash(m): {
			logCount: 10,
			logSize:  590,
			attrs:    m,
		},
	}

	assert.Equal(t, expectedData, connector.aggregatedMeterMetrics.meterMetrics)

}
func TestAggregateMeterMetricsFromMultipleLogs(t *testing.T) {
	connector, err := newConnector(zaptest.NewLogger(t), connectortest.NewNopSettings(typ), &Config{Dimensions: []Dimension{{Name: "resource.0"}}, MetricsFlushInterval: time.Second})
	require.NoError(t, err)

	testLogs := plogsgen.Generate(plogsgen.WithLogRecordCount(10), plogsgen.WithResourceAttributeStringValue("unknown_service"))
	connector.aggregateMeterMetricsFromLogs(testLogs)
	connector.aggregateMeterMetricsFromLogs(testLogs)
	connector.aggregateMeterMetricsFromLogs(testLogs)

	m := pcommon.NewMap()
	m.PutStr("resource.0", "unknown_service")
	expectedData := map[[16]byte]*meterMetric{
		xhash.MapHash(m): {
			logCount: 30,
			logSize:  1770,
			attrs:    m,
		},
	}

	assert.Equal(t, expectedData, connector.aggregatedMeterMetrics.meterMetrics)

}

func TestCollectTraceMeterMetrics(t *testing.T) {
	connector, err := newConnector(zaptest.NewLogger(t), connectortest.NewNopSettings(typ), &Config{Dimensions: []Dimension{{Name: "resource.0"}}, MetricsFlushInterval: time.Second})
	require.NoError(t, err)

	scopeMetrics := pmetric.NewScopeMetrics()

	m := pcommon.NewMap()
	m.PutStr("resource.0", "unknown_service")
	meterMetrics := meterMetric{
		spanCount: 10,
		spanSize:  590,
		attrs:     m,
	}
	timestamp := pcommon.NewTimestampFromTime(time.Now())

	connector.collectTraceMeterMetrics(scopeMetrics, &meterMetrics, timestamp)

	metrics := scopeMetrics.Metrics()
	require.Equal(t, 2, metrics.Len())

	metric := metrics.At(0)
	assert.Equal(t, metricNameSpansCount, metric.Name())
	assert.Equal(t, "1", metric.Unit())
	assert.Equal(t, int64(10), metric.Sum().DataPoints().At(0).IntValue())

	metric = metrics.At(1)
	assert.Equal(t, metricNameSpansSize, metric.Name())
	assert.Equal(t, "By", metric.Unit())
	assert.Equal(t, int64(590), metric.Sum().DataPoints().At(0).IntValue())
}

func TestCollectMetricMeterMetrics(t *testing.T) {
	connector, err := newConnector(zaptest.NewLogger(t), connectortest.NewNopSettings(typ), &Config{Dimensions: []Dimension{{Name: "resource.0"}}, MetricsFlushInterval: time.Second})
	require.NoError(t, err)

	scopeMetrics := pmetric.NewScopeMetrics()
	m := pcommon.NewMap()
	m.PutStr("resource.0", "unknown_service")
	meterMetrics := meterMetric{
		metricDataPointCount:         90,
		metricDataPointIngestedCount: 100,
		metricDataPointSize:          0,
		attrs:                        m,
	}
	timestamp := pcommon.NewTimestampFromTime(time.Now())

	connector.collectMetricMeterMetrics(scopeMetrics, &meterMetrics, timestamp)

	metrics := scopeMetrics.Metrics()
	require.Equal(t, 3, metrics.Len())

	metric := metrics.At(0)
	assert.Equal(t, metricNameMetricsDataPointsCount, metric.Name())
	assert.Equal(t, "1", metric.Unit())
	assert.Equal(t, int64(90), metric.Sum().DataPoints().At(0).IntValue())

	metric = metrics.At(1)
	assert.Equal(t, metricNameMetricsDataPointsSize, metric.Name())
	assert.Equal(t, "By", metric.Unit())
	assert.Equal(t, int64(0), metric.Sum().DataPoints().At(0).IntValue())

	metric = metrics.At(2)
	assert.Equal(t, metricNameMetricsDataPointsIngestedCount, metric.Name())
	assert.Equal(t, "1", metric.Unit())
	assert.True(t, metric.Sum().IsMonotonic())
	assert.Equal(t, pmetric.AggregationTemporalityDelta, metric.Sum().AggregationTemporality())
	assert.Equal(t, timestamp, metric.Sum().DataPoints().At(0).Timestamp())
	assert.Equal(t, m.AsRaw(), metric.Sum().DataPoints().At(0).Attributes().AsRaw())
	assert.Equal(t, int64(100), metric.Sum().DataPoints().At(0).IntValue())
}

func TestCollectLogMeterMetrics(t *testing.T) {
	connector, err := newConnector(zaptest.NewLogger(t), connectortest.NewNopSettings(typ), &Config{Dimensions: []Dimension{{Name: "resource.0"}}, MetricsFlushInterval: time.Second})
	require.NoError(t, err)

	scopeMetrics := pmetric.NewScopeMetrics()
	m := pcommon.NewMap()
	m.PutStr("resource.0", "unknown_service")
	meterMetrics := meterMetric{
		logCount: 10,
		logSize:  590,
		attrs:    m,
	}
	timestamp := pcommon.NewTimestampFromTime(time.Now())

	connector.collectLogMeterMetrics(scopeMetrics, &meterMetrics, timestamp)

	metrics := scopeMetrics.Metrics()
	require.Equal(t, 2, metrics.Len())

	metric := metrics.At(0)
	assert.Equal(t, metricNameLogsCount, metric.Name())
	assert.Equal(t, "1", metric.Unit())
	assert.Equal(t, int64(10), metric.Sum().DataPoints().At(0).IntValue())

	metric = metrics.At(1)
	assert.Equal(t, metricNameLogsSize, metric.Name())
	assert.Equal(t, "By", metric.Unit())
	assert.Equal(t, int64(590), metric.Sum().DataPoints().At(0).IntValue())
}
