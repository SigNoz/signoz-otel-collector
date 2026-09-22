package signozclickhousemetrics

import (
	"errors"
	"time"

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

	TimeBucketedSet TimeBucketedSetConfig `mapstructure:"time_bucketed_set"`

	// MetadataWriteSampleRatio, in (0, 1], is the fraction of metadata rows
	// written per batch; 1.0 (default) writes all. Opt-in; lowering it trades
	// attribute-catalog completeness for fewer writes at extreme ingest.
	MetadataWriteSampleRatio float64 `mapstructure:"metadata_write_sample_ratio"`
}

// ReductionConfig configures cardinality control. When enabled, samples and series
// land in the buffer tables with a reduced fingerprint from per-metric label-drop rules.
type ReductionConfig struct {
	Enabled bool `mapstructure:"enabled"`
	// PollInterval is how often the rules table is re-read. effective_from is set
	// ahead by the writer so poll cadence doesn't affect correctness within that margin.
	PollInterval time.Duration `mapstructure:"poll_interval"`
	RulesTable   string        `mapstructure:"rules_table"`
	// BufferSamplesTable and BufferTimeSeriesTable replace SamplesTable and
	// TimeSeriesTable as the write targets when reduction is enabled.
	BufferSamplesTable    string `mapstructure:"buffer_samples_table"`
	BufferTimeSeriesTable string `mapstructure:"buffer_time_series_table"`
}

// TimeBucketedSetConfig, when enabled, replaces the TTL cache that deduplicates
// time series registration rows with pkg/timebucketedset: one row per series
// per hour, pre-written for the next hour over pre_write_window.
type TimeBucketedSetConfig struct {
	Enabled                bool `mapstructure:"enabled"`
	timebucketedset.Config `mapstructure:",squash"`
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

	if cfg.TimeBucketedSet.Enabled {
		if err := cfg.TimeBucketedSet.WithDefaults().Validate(timeSeriesBucket); err != nil {
			return err
		}
	}

	if cfg.Reduction.Enabled {
		if cfg.Reduction.PollInterval < 5*time.Second {
			return errors.New("reduction.poll_interval must be at least 5s")
		}
		if cfg.Reduction.RulesTable == "" {
			return errors.New("reduction.rules_table must be specified")
		}
		if cfg.Reduction.BufferSamplesTable == "" {
			return errors.New("reduction.buffer_samples_table must be specified")
		}
		if cfg.Reduction.BufferTimeSeriesTable == "" {
			return errors.New("reduction.buffer_time_series_table must be specified")
		}
	}

	return nil
}
