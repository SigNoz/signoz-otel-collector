package metadataexporter

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore/to"
	"github.com/SigNoz/signoz-otel-collector/exporter/metadataexporter/internal/fieldvalues"
	"github.com/SigNoz/signoz-otel-collector/exporter/metadataexporter/internal/metadata"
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
				FieldValues: fieldvalues.Config{
					Enabled:                true,
					AsyncInsertBusyTimeout: 2 * time.Second,
					MetricsIDSetBytes:      512 << 20,
					LogsIDSetBytes:         64 << 20,
					TracesIDSetBytes:       128 << 20,
				},
			},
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

func TestFieldValuesConfigValidate(t *testing.T) {
	cfg := createDefaultConfig().(*Config)
	cfg.FieldValues.AsyncInsertBusyTimeout = -time.Second
	assert.ErrorContains(t, confmap.Validate(cfg), "async_insert_busy_timeout must be at least 0")

	cfg = createDefaultConfig().(*Config)
	cfg.FieldValues.MetricsIDSetBytes = 1 << 20
	assert.ErrorContains(t, confmap.Validate(cfg), "metrics_id_set_bytes must be at least 33554432")

	cfg = createDefaultConfig().(*Config)
	cfg.FieldValues.LogsIDSetBytes = 16 << 20
	assert.ErrorContains(t, confmap.Validate(cfg), "logs_id_set_bytes must be at least 33554432")

	cfg = createDefaultConfig().(*Config)
	cfg.FieldValues.TracesIDSetBytes = 0
	assert.ErrorContains(t, confmap.Validate(cfg), "traces_id_set_bytes must be at least 33554432")
}
