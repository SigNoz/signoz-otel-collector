package signozlogpatternconnector

import (
	"context"
	"errors"
	"fmt"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/config/configoptional"
	"go.opentelemetry.io/collector/connector"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/exporter"
	"go.opentelemetry.io/collector/exporter/exporterhelper"
	"go.opentelemetry.io/collector/pdata/plog"

	"github.com/SigNoz/signoz-otel-collector/connectors/signozlogpatternconnector/internal/metadata"
)

func NewFactory() connector.Factory {
	return connector.NewFactory(
		metadata.Type,
		func() component.Config { return createDefaultConfig() },
		connector.WithLogsToLogs(createLogsToLogs, metadata.LogsToLogsStability),
	)
}

func createLogsToLogs(ctx context.Context, set connector.Settings, cfg component.Config, next consumer.Logs) (connector.Logs, error) {
	c, ok := cfg.(*Config)
	if !ok {
		return nil, fmt.Errorf("invalid configuration type %T for %s connector", cfg, metadata.Type)
	}

	m, err := newMiner(c, set.TelemetrySettings, next)
	if err != nil {
		return nil, err
	}

	exp, err := exporterhelper.NewLogs(ctx,
		exporter.Settings{ID: set.ID, TelemetrySettings: set.TelemetrySettings, BuildInfo: set.BuildInfo},
		c, m.ConsumeLogs,
		exporterhelper.WithCapabilities(m.Capabilities()),
		// The default timeout would cap the next pipeline's own.
		exporterhelper.WithTimeout(exporterhelper.TimeoutConfig{Timeout: 0}),
		exporterhelper.WithQueue(configoptional.Some(c.QueueBatchConfig)),
		exporterhelper.WithShutdown(m.Shutdown),
	)
	if err != nil {
		return nil, errors.Join(err, m.Shutdown(ctx))
	}

	return droppingLogs{exp}, nil
}

// droppingLogs never fails the sending pipeline: a batch that doesn't fit the
// queue is dropped and counted by the queue's metrics.
type droppingLogs struct {
	exporter.Logs
}

func (c droppingLogs) ConsumeLogs(ctx context.Context, ld plog.Logs) error {
	_ = c.Logs.ConsumeLogs(ctx, ld)

	return nil
}
