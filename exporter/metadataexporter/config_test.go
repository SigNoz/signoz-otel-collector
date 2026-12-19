package metadataexporter

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore/to"
	"github.com/SigNoz/signoz-otel-collector/exporter/metadataexporter/internal/fieldvalues"
	"github.com/SigNoz/signoz-otel-collector/exporter/metadataexporter/internal/metadata"
	"github.com/SigNoz/signoz-otel-collector/pkg/timebucketedset"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/config/configoptional"
	"go.opentelemetry.io/collector/config/configretry"
	"go.opentelemetry.io/collector/confmap"
	"go.opentelemetry.io/collector/confmap/confmaptest"
	"go.opentelemetry.io/collector/exporter/exporterhelper"
)

func TestLoadConfig(t *testing.T) {
	t.Parallel()

	cm, err := confmaptest.LoadConf(filepath.Join("testdata", "config.yaml"))
	require.NoError(t, err)

	tests := []struct {
		id       component.ID
		expected component.Config
	}{
		{
			id: component.NewIDWithName(metadata.Type, ""),
			expected: &Config{
				TimeoutConfig:    exporterhelper.NewDefaultTimeoutConfig(),
				BackOffConfig:    configretry.NewDefaultBackOffConfig(),
				QueueBatchConfig: configoptional.Some(exporterhelper.NewDefaultQueueConfig()),
				DSN:              "tcp://localhost:9000",
				MaxDistinctValues: MaxDistinctValuesConfig{
					Traces: LimitsConfig{
						MaxKeys:                 100,
						MaxStringLength:         128,
						MaxStringDistinctValues: 420,
						FetchInterval:           5 * time.Minute,
					},
					Logs: LimitsConfig{
						MaxKeys:                 100,
						MaxStringLength:         64,
						MaxStringDistinctValues: 512,
						FetchInterval:           10 * time.Minute,
					},
					Metrics: LimitsConfig{
						MaxKeys:                 100,
						MaxStringLength:         16,
						MaxStringDistinctValues: 1024,
						FetchInterval:           5 * time.Minute,
					},
				},
				Cache: CacheConfig{
					Provider: CacheProviderInMemory,
					InMemory: InMemoryCacheConfig{},
					Traces: CacheLimits{
						MaxResources:              DefaultMaxResources,
						MaxCardinalityPerResource: DefaultMaxCardinalityPerResource,
						MaxTotalCardinality:       DefaultMaxTotalCardinality,
					},
					Metrics: CacheLimits{
						MaxResources:              DefaultMaxResources,
						MaxCardinalityPerResource: DefaultMaxCardinalityPerResource,
						MaxTotalCardinality:       DefaultMaxTotalCardinality,
					},
					Logs: CacheLimits{
						MaxResources:              DefaultMaxResources,
						MaxCardinalityPerResource: DefaultMaxCardinalityPerResource,
						MaxTotalCardinality:       DefaultMaxTotalCardinality,
					},
				},
				Enabled: false,
				JSON: JSONConfig{
					Enabled:                 true,
					MaxDepthTraverse:        to.Ptr(defaultJSONMaxDepthTraverse),
					MaxArrayElementsAllowed: to.Ptr(defaultJSONMaxArrayElementsAllowed),
					MaxKeysAtLevel:          to.Ptr(100),
				},
				FieldValues: func() fieldvalues.Config {
					cfg := fieldvalues.DefaultConfig()
					cfg.Enabled = true
					cfg.AsyncInsertBusyTimeout = 2 * time.Second
					return cfg
				}(),
			},
		},
		{
			id:       component.NewIDWithName(metadata.Type, "field_values"),
			expected: fieldValuesExpectedConfig(),
		},
	}

	for _, tt := range tests {
		t.Run(tt.id.String(), func(t *testing.T) {
			factory := NewFactory()
			cfg := factory.CreateDefaultConfig()

			sub, err := cm.Sub(tt.id.String())
			require.NoError(t, err)
			require.NoError(t, sub.Unmarshal(cfg))

			assert.NoError(t, confmap.Validate(cfg))
			assert.Equal(t, tt.expected, cfg)
		})
	}
}

func fieldValuesExpectedConfig() *Config {
	cfg := createDefaultConfig().(*Config)
	cfg.Enabled = true
	cfg.Cache.Provider = CacheProviderRedis
	cfg.Cache.Redis.Addr = "localhost:6379"
	cfg.FieldValues.Enabled = true
	cfg.FieldValues.Limits.MaxRecordFieldValues = 1000
	cfg.FieldValues.Limits.MaxTopLevelFieldValues = 2000
	cfg.FieldValues.Limits.MaxMetricLabelValues = 3000
	cfg.FieldValues.Cache.Provider = fieldvalues.CacheProviderRedis
	cfg.FieldValues.Cache.MaxBytes = 512 << 20
	cfg.FieldValues.Cache.TimeBucketedSet = timebucketedset.Config{MaxBuckets: 3, MaxBucketSize: 64 << 20, PreWriteWindow: 30 * time.Minute}
	cfg.FieldValues.Classification.RefreshInterval = 5 * time.Minute
	cfg.FieldValues.AlwaysInclude = []string{"service.name"}
	return cfg
}

func TestFieldValuesConfigValidate(t *testing.T) {
	cfg := createDefaultConfig().(*Config)
	cfg.FieldValues.Cache.Provider = "memcached"
	cfg.FieldValues.Limits.MaxSetsPerResource = 1
	cfg.FieldValues.AsyncInsertBusyTimeout = -time.Second
	err := confmap.Validate(cfg)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "provider must be in_memory or redis")
	assert.Contains(t, err.Error(), "max_sets_per_resource")
	assert.Contains(t, err.Error(), "async_insert_busy_timeout must be at least 0")
}
