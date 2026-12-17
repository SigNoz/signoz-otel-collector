// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package signozsignaltometricsconnector

import (
	"context"
	"fmt"

	"github.com/SigNoz/signoz-semantic-conventions/gen/go/sigsemconv"
	"github.com/google/uuid"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/connector"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/otel/attribute"
	semconv "go.opentelemetry.io/otel/semconv/v1.27.0"

	"github.com/SigNoz/signoz-otel-collector/connectors/signozsignaltometricsconnector/config"
	"github.com/SigNoz/signoz-otel-collector/connectors/signozsignaltometricsconnector/internal/metadata"
	"github.com/SigNoz/signoz-otel-collector/connectors/signozsignaltometricsconnector/program"
)

// NewFactory returns a ConnectorFactory.
func NewFactory() connector.Factory {
	return connector.NewFactory(
		metadata.Type,
		createDefaultConfig,
		connector.WithTracesToMetrics(createConnectorForSpans, metadata.TracesToMetricsStability),
		connector.WithLogsToMetrics(createConnectorForLogs, metadata.LogsToMetricsStability),
	)
}

func createDefaultConfig() component.Config {
	return &config.Config{}
}

func createConnectorForSpans(
	_ context.Context,
	settings connector.Settings,
	cfg component.Config,
	metricsConsumer consumer.Metrics,
) (connector.Traces, error) {
	compiledDefinitions, err := compileDefinitions[program.Span](cfg.(*config.Config).SpanToMetricDefinitions)
	if err != nil {
		return nil, err
	}

	return &signalToMetricsConnector{
		compiledDefinitions:  compiledDefinitions,
		metricsConsumer:      metricsConsumer,
		collectorIDAttribute: newCollectorIDAttribute(settings.Resource),
		logger:               settings.Logger,
	}, nil
}

func createConnectorForLogs(
	_ context.Context,
	settings connector.Settings,
	cfg component.Config,
	metricsConsumer consumer.Metrics,
) (connector.Logs, error) {
	compiledDefinitions, err := compileDefinitions[program.Log](cfg.(*config.Config).LogToMetricDefinitions)
	if err != nil {
		return nil, err
	}

	return &signalToMetricsConnector{
		compiledDefinitions:  compiledDefinitions,
		metricsConsumer:      metricsConsumer,
		collectorIDAttribute: newCollectorIDAttribute(settings.Resource),
		logger:               settings.Logger,
	}, nil
}

func compileDefinitions[E program.Env](definitions []config.MetricDefinition) ([]compiledDefinition, error) {
	compiledDefinitions := make([]compiledDefinition, 0, len(definitions))
	for _, definition := range definitions {
		compiled, err := compileDefinition[E](definition)
		if err != nil {
			return nil, fmt.Errorf("failed to parse metric %q: %w", definition.Name, err)
		}
		compiledDefinitions = append(compiledDefinitions, compiled)
	}
	return compiledDefinitions, nil
}

// newCollectorIDAttribute takes the collector's service.instance.id, or a
// random id when it has none.
func newCollectorIDAttribute(collectorResource pcommon.Resource) attribute.KeyValue {
	if instanceID, ok := collectorResource.Attributes().Get(string(semconv.ServiceInstanceIDKey)); ok {
		return sigsemconv.SigNozCollectorID(instanceID.AsString())
	}
	return sigsemconv.SigNozCollectorID(uuid.NewString())
}
