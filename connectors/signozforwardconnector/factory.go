package signozforwardconnector

import (
	"context"
	"fmt"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/connector"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/exporter"
	"go.opentelemetry.io/collector/exporter/exporterhelper"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/pdata/ptrace"

	"github.com/SigNoz/signoz-otel-collector/connectors/signozforwardconnector/internal/metadata"
)

func NewFactory() connector.Factory {
	return connector.NewFactory(
		metadata.Type,
		func() component.Config { return createDefaultConfig() },
		connector.WithTracesToTraces(createTracesToTraces, metadata.TracesToTracesStability),
		connector.WithMetricsToMetrics(createMetricsToMetrics, metadata.MetricsToMetricsStability),
		connector.WithLogsToLogs(createLogsToLogs, metadata.LogsToLogsStability),
	)
}

// The connectors are built from the exporter queue: pushing a batch hands it
// to the next pipeline. Their queue metrics are reported as an exporter's,
// under this connector's ID.
func exporterArgs(set connector.Settings, cfg component.Config, next consumer.Capabilities) (exporter.Settings, *Config, []exporterhelper.Option, error) {
	c, ok := cfg.(*Config)
	if !ok {
		return exporter.Settings{}, nil, nil, fmt.Errorf("invalid configuration type %T for %s connector", cfg, metadata.Type)
	}
	return exporter.Settings{ID: set.ID, TelemetrySettings: set.TelemetrySettings, BuildInfo: set.BuildInfo}, c, []exporterhelper.Option{
		exporterhelper.WithCapabilities(next),
		exporterhelper.WithTimeout(c.TimeoutConfig),
		exporterhelper.WithRetry(c.BackOffConfig),
		exporterhelper.WithQueue(c.QueueBatchConfig),
	}, nil
}

func createTracesToTraces(ctx context.Context, set connector.Settings, cfg component.Config, next consumer.Traces) (connector.Traces, error) {
	es, c, opts, err := exporterArgs(set, cfg, next.Capabilities())
	if err != nil {
		return nil, err
	}
	exp, err := exporterhelper.NewTraces(ctx, es, c, next.ConsumeTraces, opts...)
	if err != nil {
		return nil, err
	}
	return droppingTraces{exp}, nil
}

func createMetricsToMetrics(ctx context.Context, set connector.Settings, cfg component.Config, next consumer.Metrics) (connector.Metrics, error) {
	es, c, opts, err := exporterArgs(set, cfg, next.Capabilities())
	if err != nil {
		return nil, err
	}
	exp, err := exporterhelper.NewMetrics(ctx, es, c, next.ConsumeMetrics, opts...)
	if err != nil {
		return nil, err
	}
	return droppingMetrics{exp}, nil
}

func createLogsToLogs(ctx context.Context, set connector.Settings, cfg component.Config, next consumer.Logs) (connector.Logs, error) {
	es, c, opts, err := exporterArgs(set, cfg, next.Capabilities())
	if err != nil {
		return nil, err
	}
	exp, err := exporterhelper.NewLogs(ctx, es, c, next.ConsumeLogs, opts...)
	if err != nil {
		return nil, err
	}
	return droppingLogs{exp}, nil
}

// The dropping wrappers never fail the sending pipeline: a batch that doesn't
// fit the queue is dropped and counted by the queue's metrics, and an error
// would make the sender redeliver data its other exporters already stored.
type droppingTraces struct {
	exporter.Traces
}

func (c droppingTraces) ConsumeTraces(ctx context.Context, td ptrace.Traces) error {
	_ = c.Traces.ConsumeTraces(ctx, td)
	return nil
}

type droppingMetrics struct {
	exporter.Metrics
}

func (c droppingMetrics) ConsumeMetrics(ctx context.Context, md pmetric.Metrics) error {
	_ = c.Metrics.ConsumeMetrics(ctx, md)
	return nil
}

type droppingLogs struct {
	exporter.Logs
}

func (c droppingLogs) ConsumeLogs(ctx context.Context, ld plog.Logs) error {
	_ = c.Logs.ConsumeLogs(ctx, ld)
	return nil
}
