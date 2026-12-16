package signoztemplateminerexporter

import (
	"context"
	"fmt"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/exporter"
	"go.opentelemetry.io/collector/exporter/exporterhelper"
	"go.opentelemetry.io/collector/pdata/plog"

	"github.com/SigNoz/signoz-otel-collector/exporter/signoztemplateminerexporter/internal/metadata"
)

func NewFactory() exporter.Factory {
	return exporter.NewFactory(
		metadata.Type,
		func() component.Config { return createDefaultConfig() },
		exporter.WithLogs(createLogsExporter, metadata.LogsStability),
	)
}

func createLogsExporter(ctx context.Context, set exporter.Settings, cfg component.Config) (exporter.Logs, error) {
	eCfg, ok := cfg.(*Config)
	if !ok {
		return nil, fmt.Errorf("invalid configuration type %T for %s exporter", cfg, metadata.Type)
	}
	r, err := newReconciler(eCfg, set.Logger, nil)
	if err != nil {
		return nil, err
	}
	return newLogsExporter(ctx, set, eCfg, r)
}

func newLogsExporter(ctx context.Context, set exporter.Settings, cfg *Config, r *reconciler) (exporter.Logs, error) {
	exp, err := exporterhelper.NewLogs(
		ctx, set, cfg,
		r.consumeLogs,
		exporterhelper.WithCapabilities(consumer.Capabilities{MutatesData: false}),
		exporterhelper.WithQueue(cfg.QueueBatchConfig),
		exporterhelper.WithStart(r.start),
		exporterhelper.WithShutdown(r.shutdown),
	)
	if err != nil {
		return nil, err
	}
	return droppingExporter{exp}, nil
}

// droppingExporter hides the queue's errors: a sender that sees one would
// redeliver logs that the other exporters already stored.
type droppingExporter struct {
	exporter.Logs
}

func (e droppingExporter) ConsumeLogs(ctx context.Context, ld plog.Logs) error {
	_ = e.Logs.ConsumeLogs(ctx, ld)
	return nil
}
