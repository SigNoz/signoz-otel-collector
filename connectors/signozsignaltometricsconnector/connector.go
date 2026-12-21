package signozsignaltometricsconnector

import (
	"context"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/connector"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/pdata/ptrace"
	"go.opentelemetry.io/otel/attribute"
	"go.uber.org/zap"

	"github.com/SigNoz/signoz-otel-collector/connectors/signozsignaltometricsconnector/programenv"
)

var (
	_ connector.Traces = (*signalToMetricsConnector)(nil)
	_ connector.Logs   = (*signalToMetricsConnector)(nil)
)

// signalToMetricsConnector is created for one signal. Its compiledDefinitions
// are that signal's, compiled against programenv.Span or programenv.Log.
type signalToMetricsConnector struct {
	compiledDefinitions  []compiledDefinition
	metricsConsumer      consumer.Metrics
	collectorIDAttribute attribute.KeyValue
	logger               *zap.Logger
}

func (c *signalToMetricsConnector) Start(context.Context, component.Host) error {
	return nil
}

func (c *signalToMetricsConnector) Shutdown(context.Context) error {
	return nil
}

func (c *signalToMetricsConnector) Capabilities() consumer.Capabilities {
	return consumer.Capabilities{MutatesData: false}
}

func (c *signalToMetricsConnector) ConsumeTraces(ctx context.Context, traces ptrace.Traces) error {
	if len(c.compiledDefinitions) == 0 {
		return nil
	}

	metrics := c.aggregateSpansIntoMetrics(traces)
	if metrics.ResourceMetrics().Len() == 0 {
		return nil
	}

	return c.metricsConsumer.ConsumeMetrics(ctx, metrics)
}

func (c *signalToMetricsConnector) aggregateSpansIntoMetrics(traces ptrace.Traces) pmetric.Metrics {
	aggregator := newAggregator(c.compiledDefinitions, c.collectorIDAttribute, c.logger)

	for _, resourceSpans := range traces.ResourceSpans().All() {
		spanResourceAttributes := resourceSpans.Resource().Attributes()
		rawSpanResourceAttributes := spanResourceAttributes.AsRaw()
		for _, scopeSpans := range resourceSpans.ScopeSpans().All() {
			for _, span := range scopeSpans.Spans().All() {
				spanEnv := programenv.NewSpan(rawSpanResourceAttributes, span)
				aggregator.aggregateOneIntoMetrics(spanEnv, span.Attributes(), spanResourceAttributes)
			}
		}
	}

	aggregator.logSkippedSpansOrLogs()

	return aggregator.metrics
}

func (c *signalToMetricsConnector) ConsumeLogs(ctx context.Context, logs plog.Logs) error {
	if len(c.compiledDefinitions) == 0 {
		return nil
	}

	metrics := c.aggregateLogsIntoMetrics(logs)
	if metrics.ResourceMetrics().Len() == 0 {
		return nil
	}

	return c.metricsConsumer.ConsumeMetrics(ctx, metrics)
}

func (c *signalToMetricsConnector) aggregateLogsIntoMetrics(logs plog.Logs) pmetric.Metrics {
	aggregator := newAggregator(c.compiledDefinitions, c.collectorIDAttribute, c.logger)

	for _, resourceLogs := range logs.ResourceLogs().All() {
		logResourceAttributes := resourceLogs.Resource().Attributes()
		rawLogResourceAttributes := logResourceAttributes.AsRaw()
		for _, scopeLogs := range resourceLogs.ScopeLogs().All() {
			for _, record := range scopeLogs.LogRecords().All() {
				logEnv := programenv.NewLog(rawLogResourceAttributes, scopeLogs.Scope(), record)
				aggregator.aggregateOneIntoMetrics(logEnv, record.Attributes(), logResourceAttributes)
			}
		}
	}

	aggregator.logSkippedSpansOrLogs()

	return aggregator.metrics
}
