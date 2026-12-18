// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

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
)

var (
	_ connector.Traces = (*signalToMetricsConnector)(nil)
	_ connector.Logs   = (*signalToMetricsConnector)(nil)
)

// signalToMetricsConnector is created for one signal. Its compiledDefinitions
// are that signal's, compiled against program.Span or program.Log.
type signalToMetricsConnector struct {
	compiledDefinitions []compiledDefinition
	// metricsConsumer is the metrics pipeline the produced metrics go to.
	metricsConsumer consumer.Metrics
	// collectorIDAttribute is put on every data point.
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

// ConsumeTraces is called by the traces pipeline with each batch of spans.
// It turns the batch into the metrics of the span definitions and hands
// those to the metrics pipeline.
func (c *signalToMetricsConnector) ConsumeTraces(ctx context.Context, traces ptrace.Traces) error {
	if len(c.compiledDefinitions) == 0 {
		return nil
	}

	metrics := c.aggregateSpansIntoMetrics(traces)

	return c.metricsConsumer.ConsumeMetrics(ctx, metrics)
}

// aggregateSpansIntoMetrics adds every span of traces to the metric of
// every definition that measures it, and returns those metrics.
func (c *signalToMetricsConnector) aggregateSpansIntoMetrics(traces ptrace.Traces) pmetric.Metrics {
	aggregator := newAggregator(c.compiledDefinitions, c.collectorIDAttribute, c.logger)

	// Spans come grouped by resource, then by scope.
	for _, resourceSpans := range traces.ResourceSpans().All() {
		spanResourceAttributes := resourceSpans.Resource().Attributes()
		rawSpanResourceAttributes := spanResourceAttributes.AsRaw()
		for _, scopeSpans := range resourceSpans.ScopeSpans().All() {
			for _, span := range scopeSpans.Spans().All() {
				spanEnv := buildSpanEnv(rawSpanResourceAttributes, span)
				aggregator.aggregateOneIntoMetrics(spanEnv, span.Attributes(), spanResourceAttributes)
			}
		}
	}

	aggregator.logSkippedSpansOrLogs()

	return aggregator.metrics
}

// ConsumeLogs is called by the logs pipeline with each batch of log records.
// It turns the batch into the metrics of the log definitions and hands those
// to the metrics pipeline.
func (c *signalToMetricsConnector) ConsumeLogs(ctx context.Context, logs plog.Logs) error {
	if len(c.compiledDefinitions) == 0 {
		return nil
	}

	metrics := c.aggregateLogsIntoMetrics(logs)

	return c.metricsConsumer.ConsumeMetrics(ctx, metrics)
}

// aggregateLogsIntoMetrics adds every log record of logs to the metric of
// every definition that measures it, and returns those metrics.
func (c *signalToMetricsConnector) aggregateLogsIntoMetrics(logs plog.Logs) pmetric.Metrics {
	aggregator := newAggregator(c.compiledDefinitions, c.collectorIDAttribute, c.logger)

	// Log records come grouped by resource, then by scope.
	for _, resourceLogs := range logs.ResourceLogs().All() {
		logResourceAttributes := resourceLogs.Resource().Attributes()
		rawLogResourceAttributes := logResourceAttributes.AsRaw()
		for _, scopeLogs := range resourceLogs.ScopeLogs().All() {
			for _, record := range scopeLogs.LogRecords().All() {
				logEnv := buildLogEnv(rawLogResourceAttributes, scopeLogs.Scope(), record)
				aggregator.aggregateOneIntoMetrics(logEnv, record.Attributes(), logResourceAttributes)
			}
		}
	}

	aggregator.logSkippedSpansOrLogs()

	return aggregator.metrics
}
