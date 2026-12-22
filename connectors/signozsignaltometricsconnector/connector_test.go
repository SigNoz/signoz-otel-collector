// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package signozsignaltometricsconnector

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
	"github.com/open-telemetry/opentelemetry-collector-contrib/pkg/golden"
	"github.com/open-telemetry/opentelemetry-collector-contrib/pkg/pdatatest/pmetrictest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/config/configoptional"
	"go.opentelemetry.io/collector/confmap"
	"go.opentelemetry.io/collector/confmap/confmaptest"
	"go.opentelemetry.io/collector/connector"
	"go.opentelemetry.io/collector/connector/connectortest"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/consumer/consumertest"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/pdata/ptrace"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest"
	"go.uber.org/zap/zaptest/observer"

	"github.com/SigNoz/signoz-otel-collector/connectors/signozsignaltometricsconnector/config"
	"github.com/SigNoz/signoz-otel-collector/connectors/signozsignaltometricsconnector/internal/metadata"
)

func TestConnectorWithTraces(t *testing.T) {
	testCases := []struct {
		name  string
		entry string // name of the entry in testdata/traces/config.yaml
		// repeatSampledSpans adds a second copy of each span with trace state
		// ot=th:8, sampled one in two, to the input: the expected output of
		// the case counts such a span twice.
		repeatSampledSpans bool
	}{
		{name: "Sum", entry: "sum"},
		{name: "Histograms", entry: "histograms", repeatSampledSpans: true},
		{name: "MetricIdentity", entry: "metric_identity"},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			traceTestDataDir := filepath.Join("testdata", "traces")
			inputTraces, err := golden.ReadTraces(filepath.Join(traceTestDataDir, "traces.yaml"))
			require.NoError(t, err)
			if testCase.repeatSampledSpans {
				spans := inputTraces.ResourceSpans().At(0).ScopeSpans().At(0).Spans()
				for i := range spans.Len() {
					if spans.At(i).TraceState().AsRaw() == "ot=th:8" {
						spans.At(i).CopyTo(spans.AppendEmpty())
					}
				}
			}

			next := &consumertest.MetricsSink{}
			factory, settings, cfg := setupConnector(t, traceTestDataDir, testCase.entry)
			connector, err := factory.CreateTracesToMetrics(t.Context(), settings, cfg, next)
			require.NoError(t, err)
			require.IsType(t, &signalToMetricsConnector{}, connector)
			expectedMetrics, err := golden.ReadMetrics(filepath.Join(traceTestDataDir, testCase.entry+"_output.yaml"))
			require.NoError(t, err)

			require.NoError(t, connector.ConsumeTraces(t.Context(), inputTraces))
			require.Len(t, next.AllMetrics(), 1)
			assertAggregatedMetrics(t, expectedMetrics, next.AllMetrics()[0])
		})
	}
}

func TestConnectorWithLogs(t *testing.T) {
	testCases := []struct {
		name  string
		entry string // name of the entry in testdata/logs/config.yaml
	}{
		{name: "Sum", entry: "sum"},
		{name: "Histograms", entry: "histograms"},
		{name: "MetricIdentity", entry: "metric_identity"},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			logTestDataDir := filepath.Join("testdata", "logs")
			inputLogs, err := golden.ReadLogs(filepath.Join(logTestDataDir, "logs.yaml"))
			require.NoError(t, err)

			next := &consumertest.MetricsSink{}
			factory, settings, cfg := setupConnector(t, logTestDataDir, testCase.entry)
			connector, err := factory.CreateLogsToMetrics(t.Context(), settings, cfg, next)
			require.NoError(t, err)
			require.IsType(t, &signalToMetricsConnector{}, connector)
			expectedMetrics, err := golden.ReadMetrics(filepath.Join(logTestDataDir, testCase.entry+"_output.yaml"))
			require.NoError(t, err)

			require.NoError(t, connector.ConsumeLogs(t.Context(), inputLogs))
			require.Len(t, next.AllMetrics(), 1)
			assertAggregatedMetrics(t, expectedMetrics, next.AllMetrics()[0])
		})
	}
}

func TestConnectorRunTimeError(t *testing.T) {
	testCases := []struct {
		name       string
		definition config.MetricDefinition
	}{
		{
			name: "ValueFails_SkipsSpans_LogsOnce",
			definition: config.MetricDefinition{
				Name: "signoz.derived.retry.count.sum",
				Sum:  configoptional.Some(config.Sum{Value: "float(attributes['retry.count'])"}),
			},
		},
		{
			name: "ConditionFails_SkipsSpans_LogsOnce",
			definition: config.MetricDefinition{
				Name:      "signoz.derived.retried.retry.count.sum",
				Condition: "float(attributes['retry.count']) > 1",
				Sum:       configoptional.Some(config.Sum{Value: "float(attributes['retry.count'])"}),
			},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			observedCore, observedLogs := observer.New(zap.InfoLevel)
			settings := connectortest.NewNopSettings(metadata.Type)
			settings.Logger = zap.New(observedCore)
			next := &consumertest.MetricsSink{}
			cfg := &config.Config{SpanToMetricDefinitions: []config.MetricDefinition{testCase.definition}}
			connector, err := NewFactory().CreateTracesToMetrics(t.Context(), settings, cfg, next)
			require.NoError(t, err)
			traces := ptrace.NewTraces()
			spans := traces.ResourceSpans().AppendEmpty().ScopeSpans().AppendEmpty().Spans()
			spans.AppendEmpty().Attributes().PutStr("retry.count", "not-a-number")
			spans.AppendEmpty().Attributes().PutStr("retry.count", "many")
			spans.AppendEmpty().Attributes().PutStr("retry.count", "3")
			spans.AppendEmpty().Attributes().PutInt("retry.count", 4)

			require.NoError(t, connector.ConsumeTraces(t.Context(), traces))

			require.Equal(t, 1, observedLogs.Len())
			logged := observedLogs.All()[0]
			assert.Equal(t, zap.WarnLevel, logged.Level)
			assert.Equal(t, "program failed, skipped spans or log records", logged.Message)
			assert.Equal(t, testCase.definition.Name, logged.ContextMap()["name"])
			assert.EqualValues(t, 2, logged.ContextMap()["skipped"])
			assert.Contains(t, logged.ContextMap()["first_error"], "float(not-a-number)")
			require.Len(t, next.AllMetrics(), 1)
			metrics := next.AllMetrics()[0]
			require.Equal(t, 1, metrics.MetricCount())
			dataPoints := metrics.ResourceMetrics().At(0).ScopeMetrics().At(0).Metrics().At(0).Sum().DataPoints()
			require.Equal(t, 1, dataPoints.Len())
			assert.InDelta(t, 7.0, dataPoints.At(0).DoubleValue(), 0)
		})
	}
}

func TestConnectorWithoutDefinitions(t *testing.T) {
	factory := NewFactory()
	settings := connectortest.NewNopSettings(metadata.Type)
	next := &consumertest.MetricsSink{}

	tracesConnector, err := factory.CreateTracesToMetrics(t.Context(), settings, factory.CreateDefaultConfig(), next)
	require.NoError(t, err)
	logsConnector, err := factory.CreateLogsToMetrics(t.Context(), settings, factory.CreateDefaultConfig(), next)
	require.NoError(t, err)

	inputTraces, err := golden.ReadTraces(filepath.Join("testdata", "traces", "traces.yaml"))
	require.NoError(t, err)
	inputLogs, err := golden.ReadLogs(filepath.Join("testdata", "logs", "logs.yaml"))
	require.NoError(t, err)

	assert.NoError(t, tracesConnector.ConsumeTraces(t.Context(), inputTraces))
	assert.NoError(t, logsConnector.ConsumeLogs(t.Context(), inputLogs))
	assert.Empty(t, next.AllMetrics())
}

func TestConnectorWithoutMatches(t *testing.T) {
	factory := NewFactory()
	settings := connectortest.NewNopSettings(metadata.Type)
	next := &consumertest.MetricsSink{}
	cfg := &config.Config{
		SpanToMetricDefinitions: []config.MetricDefinition{{
			Name:      "signoz.derived.span.count",
			Condition: "name == 'no-such-span'",
			Sum:       configoptional.Some(config.Sum{Value: "1"}),
		}},
		LogToMetricDefinitions: []config.MetricDefinition{{
			Name:       "signoz.derived.log.count",
			Attributes: []config.Attribute{{Key: "no.such.attribute"}},
			Sum:        configoptional.Some(config.Sum{Value: "1"}),
		}},
	}

	tracesConnector, err := factory.CreateTracesToMetrics(t.Context(), settings, cfg, next)
	require.NoError(t, err)
	logsConnector, err := factory.CreateLogsToMetrics(t.Context(), settings, cfg, next)
	require.NoError(t, err)

	inputTraces, err := golden.ReadTraces(filepath.Join("testdata", "traces", "traces.yaml"))
	require.NoError(t, err)
	inputLogs, err := golden.ReadLogs(filepath.Join("testdata", "logs", "logs.yaml"))
	require.NoError(t, err)

	assert.NoError(t, tracesConnector.ConsumeTraces(t.Context(), inputTraces))
	assert.NoError(t, logsConnector.ConsumeLogs(t.Context(), inputLogs))
	assert.Empty(t, next.AllMetrics())
}

func TestNewCollectorIDAttribute(t *testing.T) {
	testCases := []struct {
		name          string
		buildResource func() pcommon.Resource
		expected      string
	}{
		{
			name: "WithServiceInstanceID",
			buildResource: func() pcommon.Resource {
				resource := pcommon.NewResource()
				resource.Attributes().PutStr("service.instance.id", "0b6f3c1e-2d4a-4f7b-8c9d-1e2f3a4b5c6d")
				return resource
			},
			expected: "0b6f3c1e-2d4a-4f7b-8c9d-1e2f3a4b5c6d",
		},
		{
			name:          "WithoutServiceInstanceID_RandomUUID",
			buildResource: pcommon.NewResource,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			collectorID := newCollectorIDAttribute(testCase.buildResource())

			assert.Equal(t, "signoz.collector.id", string(collectorID.Key))
			if testCase.expected != "" {
				assert.Equal(t, testCase.expected, collectorID.Value.AsString())
				return
			}
			_, err := uuid.Parse(collectorID.Value.AsString())
			assert.NoError(t, err)
		})
	}
}

func BenchmarkConnectorWithTraces(b *testing.B) {
	benchCases := []struct {
		name         string
		attributeKey string
	}{
		{name: "NoMatch", attributeKey: "nonexistent.attribute"},
		{name: "AllMatch"},
		{name: "PartialMatch", attributeKey: "http.response.status_code"},
	}
	for _, bc := range benchCases {
		b.Run(bc.name, func(b *testing.B) {
			factory := NewFactory()
			settings := connectortest.NewNopSettings(metadata.Type)
			next, err := consumer.NewMetrics(func(context.Context, pmetric.Metrics) error { return nil })
			require.NoError(b, err)
			cfg := &config.Config{SpanToMetricDefinitions: newBenchMetricDefinitions(bc.attributeKey)}
			require.NoError(b, cfg.Validate())
			connector, err := factory.CreateTracesToMetrics(b.Context(), settings, cfg, next)
			require.NoError(b, err)
			inputTraces, err := golden.ReadTraces("testdata/traces/traces.yaml")
			require.NoError(b, err)
			b.ReportAllocs()
			for b.Loop() {
				if err := connector.ConsumeTraces(b.Context(), inputTraces); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkConnectorWithLogs(b *testing.B) {
	benchCases := []struct {
		name         string
		attributeKey string
	}{
		{name: "NoMatch", attributeKey: "nonexistent.attribute"},
		{name: "AllMatch"},
		{name: "PartialMatch", attributeKey: "log.foo"},
	}
	for _, bc := range benchCases {
		b.Run(bc.name, func(b *testing.B) {
			factory := NewFactory()
			settings := connectortest.NewNopSettings(metadata.Type)
			next, err := consumer.NewMetrics(func(context.Context, pmetric.Metrics) error { return nil })
			require.NoError(b, err)
			cfg := &config.Config{LogToMetricDefinitions: newBenchMetricDefinitions(bc.attributeKey)}
			require.NoError(b, cfg.Validate())
			connector, err := factory.CreateLogsToMetrics(b.Context(), settings, cfg, next)
			require.NoError(b, err)
			inputLogs, err := golden.ReadLogs("testdata/logs/logs.yaml")
			require.NoError(b, err)
			b.ReportAllocs()
			for b.Loop() {
				if err := connector.ConsumeLogs(b.Context(), inputLogs); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func newBenchMetricDefinitions(attributeKey string) []config.MetricDefinition {
	var selectedAttributes []config.Attribute
	if attributeKey != "" {
		selectedAttributes = []config.Attribute{{Key: attributeKey}}
	}
	selectedResourceAttributes := []config.Attribute{
		{Key: "resource.foo"},
		{Key: "404.attribute"},
	}
	return []config.MetricDefinition{
		{
			Name:                      "signoz.derived.test.histogram",
			Description:               "Test histogram",
			Unit:                      "ms",
			IncludeResourceAttributes: selectedResourceAttributes,
			Attributes:                selectedAttributes,
			Histogram: configoptional.Some(config.Histogram{
				Buckets: []float64{2, 4, 6, 8, 10, 50, 100, 200, 400, 800, 1000, 1400, 2000, 5000, 10_000, 15_000},
				Value:   "1.4",
			}),
		},
		{
			Name:                      "signoz.derived.test.sum",
			Description:               "Test sum",
			Unit:                      "ms",
			IncludeResourceAttributes: selectedResourceAttributes,
			Attributes:                selectedAttributes,
			Sum: configoptional.Some(config.Sum{
				Value: "5.4",
			}),
		},
	}
}

// setupConnector loads entry from the config.yaml in signalTestDataDir.
func setupConnector(
	t *testing.T, signalTestDataDir, entry string,
) (connector.Factory, connector.Settings, component.Config) {
	t.Helper()
	factory := NewFactory()
	settings := connectortest.NewNopSettings(metadata.Type)
	newTelemetryResource(t).CopyTo(settings.Resource)
	settings.Logger = zaptest.NewLogger(t, zaptest.Level(zapcore.DebugLevel))

	cfg := createDefaultConfig()
	cm, err := confmaptest.LoadConf(filepath.Join(signalTestDataDir, "config.yaml"))
	require.NoError(t, err)
	sub, err := cm.Sub(component.NewIDWithName(metadata.Type, entry).String())
	require.NoError(t, err)
	require.NoError(t, sub.Unmarshal(&cfg))
	require.NoError(t, confmap.Validate(cfg))

	return factory, settings, cfg
}

func newTelemetryResource(t *testing.T) pcommon.Resource {
	t.Helper()

	r := pcommon.NewResource()
	r.Attributes().PutStr("service.instance.id", "627cc493-f310-47de-96bd-71410b7dec09")
	r.Attributes().PutStr("service.name", "signal_to_metrics")
	r.Attributes().PutStr("service.namespace", "test")
	return r
}

func assertAggregatedMetrics(t *testing.T, expected, actual pmetric.Metrics) {
	t.Helper()
	assert.NoError(t, pmetrictest.CompareMetrics(
		expected, actual,
		pmetrictest.IgnoreResourceMetricsOrder(),
		pmetrictest.IgnoreMetricDataPointsOrder(),
		pmetrictest.IgnoreMetricsOrder(),
		pmetrictest.IgnoreTimestamp(),
		pmetrictest.IgnoreStartTimestamp(),
	))
}
