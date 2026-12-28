package signozclickhousemetrics

import (
	"errors"
	"fmt"

	"github.com/SigNoz/signoz-otel-collector/pkg/changes"
	"github.com/SigNoz/signoz-otel-collector/pkg/metering"
	"github.com/SigNoz/signoz-otel-collector/pkg/metricreductionrule"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/config/configoptional"
	"go.opentelemetry.io/collector/config/configretry"
	"go.opentelemetry.io/collector/exporter/exporterhelper"

	"github.com/SigNoz/signoz-otel-collector/pkg/timebucketedset"
)

// Config defines configuration for ClickHouse Metrics exporter.
type Config struct {
	exporterhelper.TimeoutConfig `mapstructure:",squash"`                                 // squash ensures fields are correctly decoded in embedded struct.
	BackOffConfig                configretry.BackOffConfig                                `mapstructure:"retry_on_failure"`
	QueueBatchConfig             configoptional.Optional[exporterhelper.QueueBatchConfig] `mapstructure:"sending_queue"`

	DSN string `mapstructure:"dsn"`

	EnableExpHist bool `mapstructure:"enable_exp_hist"`

	Database        string `mapstructure:"database"`
	SamplesTable    string `mapstructure:"samples_table"`
	TimeSeriesTable string `mapstructure:"time_series_table"`
	// Deprecated: ignored; DD sketches are no longer written.
	ExpHistTable  string `mapstructure:"exp_hist_table"`
	MetadataTable string `mapstructure:"metadata_table"`

	Reduction ReductionConfig `mapstructure:"reduction"`
	// Rules names the signozmetricreductionrules extension to read reduction rules from.
	// Reduction is on when it is set and the extension is enabled.
	Rules *metricreductionrule.Config `mapstructure:"rules"`

	// MeterDimensions are the resource attributes a reduced series' meter
	// fingerprint is built from.
	MeterDimensions []metering.Dimension `mapstructure:"meter_dimensions"`

	// TimeBucketedSet sizes the set that keeps time series rows to one per series
	// per hour, pre-written for the next hour over pre_write_window.
	TimeBucketedSet timebucketedset.Config `mapstructure:"time_bucketed_set"`

	// MetadataWriteSampleRatio, in (0, 1], is the fraction of metadata rows
	// written per batch; 1.0 (default) writes all. Opt-in; lowering it trades
	// attribute-catalog completeness for fewer writes at extreme ingest.
	MetadataWriteSampleRatio float64 `mapstructure:"metadata_write_sample_ratio"`

	// Changes configures the writer of the deployments detected from metrics.
	Changes changes.Config `mapstructure:"changes"`
}

// ReductionConfig configures cardinality control. When the signozmetricreductionrules
// extension is enabled, samples and series land in the buffer tables with a reduced
// fingerprint from per-metric label-drop rules.
type ReductionConfig struct {
	// BufferSamplesTable and BufferTimeSeriesTable replace SamplesTable and
	// TimeSeriesTable as the write targets when reduction is enabled.
	BufferSamplesTable    string `mapstructure:"buffer_samples_table"`
	BufferTimeSeriesTable string `mapstructure:"buffer_time_series_table"`
}

var _ component.Config = (*Config)(nil)

// Validate checks if the exporter configuration is valid
func (cfg *Config) Validate() error {
	if cfg.DSN == "" {
		return errors.New("dsn must be specified")
	}
	if qc := cfg.QueueBatchConfig.Get(); qc != nil {
		if err := qc.Validate(); err != nil {
			return err
		}
	}

	if err := cfg.TimeoutConfig.Validate(); err != nil {
		return err
	}

	if err := cfg.BackOffConfig.Validate(); err != nil {
		return err
	}

	if cfg.MetadataWriteSampleRatio <= 0 || cfg.MetadataWriteSampleRatio > 1 {
		return errors.New("metadata_write_sample_ratio must be in (0, 1]")
	}

	if err := cfg.TimeBucketedSet.WithDefaults().Validate(timeSeriesBucket); err != nil {
		return err
	}

	if err := metering.ValidateDimensions(cfg.MeterDimensions); err != nil {
		return fmt.Errorf("meter_dimensions: %w", err)
	}

	if cfg.Rules != nil {
		if cfg.Reduction.BufferSamplesTable == "" {
			return errors.New("reduction.buffer_samples_table must be specified")
		}
		if cfg.Reduction.BufferTimeSeriesTable == "" {
			return errors.New("reduction.buffer_time_series_table must be specified")
		}
	}

	if cfg.Changes.Enabled {
		return cfg.Changes.Validate()
	}

	return nil
}
