package signozclickhousemetrics

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/confmap"

	"github.com/SigNoz/signoz-otel-collector/pkg/changes"
	"github.com/SigNoz/signoz-otel-collector/pkg/metering"
	"github.com/SigNoz/signoz-otel-collector/pkg/metricreductionrule"
	"github.com/SigNoz/signoz-otel-collector/pkg/timebucketedset"
)

func TestConfig_Validate(t *testing.T) {
	cfg := &Config{}
	err := cfg.Validate()
	require.Error(t, err)
}

func TestConfig_Validate_Valid(t *testing.T) {
	cfg := &Config{
		DSN:                      "tcp://localhost:9000?database=default",
		MetadataWriteSampleRatio: 1.0,
	}
	err := cfg.Validate()
	require.NoError(t, err)
}

func TestConfig_Validate_MetadataWriteSampleRatio(t *testing.T) {
	base := func() *Config {
		return &Config{
			DSN: "tcp://localhost:9000?database=default",
		}
	}
	for _, valid := range []float64{0.01, 0.5, 1.0} {
		cfg := base()
		cfg.MetadataWriteSampleRatio = valid
		require.NoError(t, cfg.Validate(), "ratio %v should be valid", valid)
	}
	for _, invalid := range []float64{0, -0.1, 1.5} {
		cfg := base()
		cfg.MetadataWriteSampleRatio = invalid
		require.Error(t, cfg.Validate(), "ratio %v should be rejected", invalid)
	}
}

func TestConfig_Validate_TimeBucketedSet(t *testing.T) {
	testCases := []struct {
		name    string
		set     timebucketedset.Config
		wantErr bool
	}{
		{name: "ZeroValues_TakeDefaults"},
		{name: "PreWriteWindowNotUnderBucket_Rejected", set: timebucketedset.Config{PreWriteWindow: time.Hour}, wantErr: true},
		{name: "SingleBucket_Rejected", set: timebucketedset.Config{MaxBuckets: 1}, wantErr: true},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			cfg := &Config{
				DSN:                      "tcp://localhost:9000?database=default",
				MetadataWriteSampleRatio: 1.0,
				TimeBucketedSet:          testCase.set,
			}
			err := cfg.Validate()
			if testCase.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestConfig_Unmarshal_TimeBucketedSet(t *testing.T) {
	cfg := NewFactory().CreateDefaultConfig()
	conf := confmap.NewFromStringMap(map[string]any{
		"dsn": "tcp://localhost:9000?database=default",
		"time_bucketed_set": map[string]any{
			"max_buckets":      4,
			"max_bucket_size":  64 << 20,
			"pre_write_window": "10m",
		},
	})
	require.NoError(t, conf.Unmarshal(cfg))
	require.NoError(t, cfg.(*Config).Validate())
	assert.Equal(t, timebucketedset.Config{MaxBuckets: 4, MaxBucketSize: 64 << 20, PreWriteWindow: 10 * time.Minute}, cfg.(*Config).TimeBucketedSet)
}

func TestConfig_Validate_ReductionBufferTables(t *testing.T) {
	rules := &metricreductionrule.Config{Extension: component.MustNewID("signozmetricreductionrules")}
	testCases := []struct {
		name      string
		rules     *metricreductionrule.Config
		reduction ReductionConfig
		err       string
	}{
		{name: "NoRules_EmptyTables_Valid"},
		{name: "Rules_BothTables_Valid", rules: rules, reduction: ReductionConfig{BufferSamplesTable: "samples_buffer", BufferTimeSeriesTable: "ts_buffer"}},
		{name: "Rules_EmptySamplesTable_Error", rules: rules, reduction: ReductionConfig{BufferTimeSeriesTable: "time_series_buffer"}, err: "reduction.buffer_samples_table must be specified"},
		{name: "Rules_EmptyTimeSeriesTable_Error", rules: rules, reduction: ReductionConfig{BufferSamplesTable: "distributed_samples_buffer"}, err: "reduction.buffer_time_series_table must be specified"},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			cfg := &Config{
				DSN:                      "tcp://localhost:9000?database=default",
				MetadataWriteSampleRatio: 1.0,
				Rules:                    testCase.rules,
				Reduction:                testCase.reduction,
			}
			err := cfg.Validate()
			if testCase.err != "" {
				assert.EqualError(t, err, testCase.err)
				return
			}
			assert.NoError(t, err)
		})
	}
}

func TestConfig_Validate_MeterDimensions(t *testing.T) {
	cfg := &Config{
		DSN:                      "tcp://localhost:9000?database=default",
		MetadataWriteSampleRatio: 1.0,
		MeterDimensions:          []metering.Dimension{{Name: "host.name"}, {Name: "host.name"}},
	}
	assert.EqualError(t, cfg.Validate(), "meter_dimensions: duplicate dimension name host.name")
}

func TestConfig_Validate_Changes(t *testing.T) {
	testCases := []struct {
		name    string
		changes changes.Config
		err     string
	}{
		{name: "Disabled_ZeroValues_Valid"},
		{name: "Enabled_Defaults_Valid", changes: changes.Config{Enabled: true, MaxPast: 24 * time.Hour, MaxFuture: 10 * time.Minute, MaxVersionsPerDay: 100}},
		{name: "Enabled_ZeroMaxVersionsPerDay_Error", changes: changes.Config{Enabled: true, MaxPast: 12 * time.Hour, MaxFuture: 5 * time.Minute}, err: "changes::max_versions_per_day must be positive"},
		{name: "Enabled_ZeroMaxPast_Error", changes: changes.Config{Enabled: true, MaxFuture: time.Minute, MaxVersionsPerDay: 50}, err: "changes::max_past must be positive"},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			cfg := &Config{
				DSN:                      "tcp://localhost:9000?database=default",
				MetadataWriteSampleRatio: 1.0,
				Changes:                  testCase.changes,
			}

			err := cfg.Validate()
			if testCase.err != "" {
				assert.EqualError(t, err, testCase.err)
				return
			}

			assert.NoError(t, err)
		})
	}
}

func TestCreateDefaultConfig_Changes(t *testing.T) {
	cfg := createDefaultConfig().(*Config)

	assert.Equal(t, changes.DefaultConfig(), cfg.Changes)
	assert.False(t, cfg.Changes.Enabled)
}
