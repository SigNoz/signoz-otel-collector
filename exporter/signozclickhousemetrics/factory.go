package signozclickhousemetrics

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	internalmetadata "github.com/SigNoz/signoz-otel-collector/exporter/signozclickhousemetrics/internal/metadata"
	"github.com/SigNoz/signoz-otel-collector/pkg/changes"
	"github.com/SigNoz/signoz-otel-collector/pkg/metering"
	"github.com/SigNoz/signoz-otel-collector/pkg/timebucketedset"
	"github.com/SigNoz/signoz-otel-collector/usage"
	"github.com/google/uuid"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/config/configoptional"
	"go.opentelemetry.io/collector/config/configretry"
	"go.opentelemetry.io/collector/exporter"
	"go.opentelemetry.io/collector/exporter/exporterhelper"
	"go.opentelemetry.io/collector/pipeline"
)

// NewFactory creates a new ClickHouse Metrics exporter.
func NewFactory() exporter.Factory {
	return exporter.NewFactory(
		internalmetadata.Type,
		createDefaultConfig,
		exporter.WithMetrics(createMetricsExporter, internalmetadata.MetricsStability))
}

func createMetricsExporter(ctx context.Context, set exporter.Settings,
	cfg component.Config) (exporter.Metrics, error) {

	chCfg, ok := cfg.(*Config)
	if !ok {
		return nil, errors.New("invalid configuration")
	}

	connOptions, err := clickhouse.ParseDSN(chCfg.DSN)
	if err != nil {
		return nil, err
	}

	conn, err := clickhouse.Open(connOptions)
	if err != nil {
		return nil, err
	}

	id := uuid.New()
	usageOpts := usage.Options{
		ReportingInterval: usage.DefaultCollectionInterval,
		ReducedUsageTables: []string{
			"distributed_samples_v4_reduced_last_60s",
			"distributed_samples_v4_reduced_sum_60s",
		},
	}
	collector := usage.NewUsageCollector(
		id,
		conn,
		usageOpts,
		"signoz_metrics",
		UsageExporter,
		set.Logger,
	)

	opts := []ExporterOption{
		WithConfig(chCfg),
		WithConn(conn),
		WithLogger(set.Logger),
		WithMeter(set.MeterProvider.Meter(internalmetadata.ScopeName)),
		WithEnableExpHist(chCfg.EnableExpHist),
		WithSettings(set),
		WithUsageCollector(collector),
		WithExporterID(id),
	}

	if chCfg.Changes.Enabled {
		changesWriter, err := changes.NewWriter(chCfg.Changes, changes.Settings{
			Signal:     pipeline.SignalMetrics,
			Conn:       conn,
			Logger:     set.Logger,
			Telemetry:  set.TelemetrySettings,
			ExporterID: set.ID.String(),
		})
		if err != nil {
			return nil, fmt.Errorf("failed to create changes writer: %w", err)
		}

		opts = append(opts, WithChangesWriter(changesWriter))
	}

	chExporter, err := NewClickHouseExporter(opts...)
	if err != nil {
		return nil, err
	}

	exporter, err := exporterhelper.NewMetrics(
		ctx,
		set,
		cfg,
		chExporter.PushMetrics,
		exporterhelper.WithTimeout(chCfg.TimeoutConfig),
		exporterhelper.WithQueue(chCfg.QueueBatchConfig),
		exporterhelper.WithRetry(chCfg.BackOffConfig),
		exporterhelper.WithStart(chExporter.Start),
		exporterhelper.WithShutdown(chExporter.Shutdown),
	)

	if err != nil {
		return nil, err
	}

	return exporter, nil
}

func createDefaultConfig() component.Config {
	timeBucketedSet := timebucketedset.DefaultConfig()
	timeBucketedSet.PreWriteWindow = 15 * time.Minute
	return &Config{
		TimeoutConfig:    exporterhelper.NewDefaultTimeoutConfig(),
		BackOffConfig:    configretry.NewDefaultBackOffConfig(),
		QueueBatchConfig: configoptional.Some(exporterhelper.NewDefaultQueueConfig()),
		DSN:              "tcp://localhost:9000",
		EnableExpHist:    false,
		Database:         "signoz_metrics",
		SamplesTable:     "distributed_samples_v4",
		TimeSeriesTable:  "distributed_time_series_v4",
		ExpHistTable:     "distributed_exp_hist",
		MetadataTable:    "distributed_metadata",
		MeterDimensions:  metering.DefaultDimensions(),
		Reduction: ReductionConfig{
			BufferSamplesTable:    "distributed_samples_v4_buffer",
			BufferTimeSeriesTable: "distributed_time_series_v4_buffer",
		},
		MetadataWriteSampleRatio: 1.0,
		TimeBucketedSet:          timeBucketedSet,
		Changes:                  changes.DefaultConfig(),
	}
}
