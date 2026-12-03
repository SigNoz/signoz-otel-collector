package fieldvalues

import (
	"errors"
	"fmt"
	"time"

	"github.com/SigNoz/signoz-otel-collector/pkg/timebucketedset"
)

// CacheProvider names the key cache that is shared by the collectors of a
// tenant. The local key cache is always used; a shared provider adds a second
// level that removes repeat inserts across collectors.
type CacheProvider string

const (
	CacheProviderInMemory CacheProvider = "in_memory"
	CacheProviderRedis    CacheProvider = "redis"
)

// LimitsConfig holds the limits for logs and traces. Of these, metrics have
// only MaxMetricLabelValues, MaxResourceFieldValues and MaxValueBytes.
type LimitsConfig struct {
	// MaxRecordFieldValues is the number of distinct values per day above which
	// a record field leaves the set hash. Each collector still writes up to one
	// more value per day (the sample).
	MaxRecordFieldValues uint64 `mapstructure:"max_record_field_values"`
	// MaxTopLevelFieldValues replaces MaxRecordFieldValues for the fields of
	// the span and log field contexts, such as the name of a span.
	MaxTopLevelFieldValues uint64 `mapstructure:"max_top_level_field_values"`
	// MaxMetricLabelValues replaces MaxRecordFieldValues for the labels and
	// the scope fields of a metric. The count is for each metric.
	MaxMetricLabelValues uint64 `mapstructure:"max_metric_label_values"`
	// MaxResourceFieldValues is the number of distinct values per day above
	// which a resource field leaves the resource identity. Its values are still
	// written.
	MaxResourceFieldValues uint64 `mapstructure:"max_resource_field_values"`
	// MaxValueBytes is the longest value that is stored.
	MaxValueBytes int `mapstructure:"max_value_bytes"`
	// MaxFieldsPerSignal is the number of field places per day on one
	// collector, for logs and traces. For metrics, the memory of the tracker
	// bounds the places, as each label has a place for each metric.
	MaxFieldsPerSignal int `mapstructure:"max_fields_per_signal"`
	// MaxSetsPerResource is the number of new sets per resource per window on
	// one collector, for each coarse step.
	MaxSetsPerResource int `mapstructure:"max_sets_per_resource"`
	// MaxOutsidePairsPerResource is the number of new keys of pairs outside the
	// hash per resource per window on one collector, for each coarse step.
	MaxOutsidePairsPerResource int `mapstructure:"max_outside_pairs_per_resource"`
}

// CacheConfig sizes the local key cache and selects the shared one.
type CacheConfig struct {
	Provider CacheProvider `mapstructure:"provider"`
	// MaxBytes is the memory of one writer (one signal of one exporter): three
	// quarters for the key cache and one quarter for the value tracker and the
	// resource states. With 0, the writers of the process share 10% of the Go
	// memory limit, between 64 MiB and 1 GiB, or 256 MiB without a limit, and
	// share their key caches above a floor each.
	MaxBytes uint64 `mapstructure:"max_bytes"`
	// ReserveShare is the share of the local cache kept for overflow sets.
	ReserveShare float64 `mapstructure:"reserve_share"`
	// Window is the time in which each set, pair and resource is written once
	// per collector. It must divide a UTC day.
	Window time.Duration `mapstructure:"window"`
	// TimeBucketedSet configures the set that keeps the keys of each window.
	// In the last pre_write_window of a window, a key seen again is also
	// written for the next window, from a time set by its hash, so the writes
	// of a new window are spread over this time. The daily sample of
	// high-cardinality fields is spread over the first pre_write_window of
	// each UTC day. With max_buckets 0, the set has two buckets: the window
	// and the next one. With max_bucket_size 0, the size of a bucket comes
	// from the memory of the writer; a size that is set replaces it, and the
	// writer then does not share its key cache with other writers.
	TimeBucketedSet timebucketedset.Config `mapstructure:"time_bucketed_set"`
}

// timeBucketedSet gives the config of the set with the bucket count filled
// in, and the smallest bucket when the size comes from the memory of the
// writer.
func (c CacheConfig) timeBucketedSet() timebucketedset.Config {
	cfg := c.TimeBucketedSet
	if cfg.MaxBuckets == 0 {
		cfg.MaxBuckets = cacheBuckets
	}
	if cfg.MaxBucketSize == 0 {
		cfg.MaxBucketSize = minBucketBytes
	}
	return cfg
}

// ClassificationConfig controls the reads of the fields over the limit.
type ClassificationConfig struct {
	RefreshInterval time.Duration `mapstructure:"refresh_interval"`
	// LookbackDays is the number of days, today included, on which a field
	// over the limit stays out of the hash.
	LookbackDays int `mapstructure:"lookback_days"`
}

// Config is the field_values section of the metadata exporter.
type Config struct {
	Enabled bool `mapstructure:"enabled"`
	// Source is the space inside the signal, such as "meter" for metrics. It
	// is empty for the default space.
	Source string `mapstructure:"source"`

	Limits         LimitsConfig         `mapstructure:"limits"`
	Cache          CacheConfig          `mapstructure:"cache"`
	Classification ClassificationConfig `mapstructure:"classification"`

	// AlwaysInclude names fields that have no value limit and that no coarse
	// step takes out of the hash. A resource at its set limit with no other
	// field to take out still goes to its overflow set.
	AlwaysInclude []string `mapstructure:"always_include"`

	// AsyncInsertBusyTimeout turns on async inserts: the server joins the
	// inserts that arrive in this time into one part per table and shard. The
	// writer does not wait for the flush, so a failed flush is not seen, and
	// its keys stay cached with no rows until the window ends. Clusters with
	// more shards need a longer time. 0 sends sync inserts.
	AsyncInsertBusyTimeout time.Duration `mapstructure:"async_insert_busy_timeout"`
}

func DefaultConfig() Config {
	return Config{
		Enabled: true,
		Limits: LimitsConfig{
			MaxRecordFieldValues:       1024,
			MaxTopLevelFieldValues:     4096,
			MaxMetricLabelValues:       5000,
			MaxResourceFieldValues:     100000,
			MaxValueBytes:              256,
			MaxFieldsPerSignal:         4096,
			MaxSetsPerResource:         16384,
			MaxOutsidePairsPerResource: 16384,
		},
		Cache: CacheConfig{
			Provider:        CacheProviderInMemory,
			ReserveShare:    0.1,
			Window:          24 * time.Hour,
			TimeBucketedSet: timebucketedset.Config{PreWriteWindow: time.Hour},
		},
		Classification: ClassificationConfig{
			RefreshInterval: 15 * time.Minute,
			LookbackDays:    7,
		},
		AsyncInsertBusyTimeout: time.Second,
	}
}

func (c *Config) Validate() error {
	var errs []error
	if c.Limits.MaxRecordFieldValues == 0 || c.Limits.MaxTopLevelFieldValues == 0 || c.Limits.MaxMetricLabelValues == 0 || c.Limits.MaxResourceFieldValues == 0 {
		errs = append(errs, errors.New("field_values.limits: field value limits must be positive"))
	}
	if c.Limits.MaxValueBytes <= 0 || c.Limits.MaxFieldsPerSignal <= 0 {
		errs = append(errs, errors.New("field_values.limits: max_value_bytes and max_fields_per_signal must be positive"))
	}
	if c.Limits.MaxSetsPerResource < 2 || c.Limits.MaxOutsidePairsPerResource < 1 {
		errs = append(errs, errors.New("field_values.limits: max_sets_per_resource must be at least 2 and max_outside_pairs_per_resource at least 1"))
	}
	if c.Cache.Provider != CacheProviderInMemory && c.Cache.Provider != CacheProviderRedis {
		errs = append(errs, errors.New("field_values.cache: provider must be in_memory or redis"))
	}
	if c.Cache.ReserveShare <= 0 || c.Cache.ReserveShare >= 1 {
		errs = append(errs, errors.New("field_values.cache: reserve_share must be between 0 and 1"))
	}
	if c.Cache.Window < time.Minute || (24*time.Hour)%c.Cache.Window != 0 {
		errs = append(errs, errors.New("field_values.cache: window must be at least 1m and divide 24h"))
	}
	if err := c.Cache.timeBucketedSet().Validate(c.Cache.Window); err != nil {
		errs = append(errs, fmt.Errorf("field_values.cache: %w", err))
	}
	if c.AsyncInsertBusyTimeout < 0 {
		errs = append(errs, errors.New("field_values: async_insert_busy_timeout must be at least 0"))
	}
	if c.Classification.RefreshInterval < time.Second {
		errs = append(errs, errors.New("field_values.classification: refresh_interval must be at least 1s"))
	}
	if c.Classification.LookbackDays < 1 || c.Classification.LookbackDays > 30 {
		errs = append(errs, errors.New("field_values.classification: lookback_days must be between 1 and 30"))
	}
	return errors.Join(errs...)
}
