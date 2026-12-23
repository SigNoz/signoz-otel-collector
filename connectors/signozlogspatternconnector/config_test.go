package signozlogspatternconnector

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/config/configoptional"
	"go.opentelemetry.io/collector/confmap/confmaptest"
	"go.opentelemetry.io/collector/exporter/exporterhelper"

	"github.com/SigNoz/signoz-otel-collector/connectors/signozlogspatternconnector/internal/metadata"
)

func TestLoadConfig(t *testing.T) {
	custom := createDefaultConfig()
	custom.Depth = 5
	custom.SimThreshold = 0.5
	custom.MaxTrackedPatterns = 2000
	custom.Timeout = 10 * time.Second
	q := custom.QueueBatchConfig.Get()
	q.QueueSize = 500
	q.NumConsumers = 4

	testCases := []struct {
		name   string
		expect *Config
	}{
		{name: "default_config", expect: createDefaultConfig()},
		{name: "custom", expect: custom},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			cm, err := confmaptest.LoadConf(filepath.Join("testdata", "config.yaml"))
			require.NoError(t, err)
			cfg := NewFactory().CreateDefaultConfig()
			sub, err := cm.Sub(component.NewIDWithName(metadata.Type, testCase.name).String())
			require.NoError(t, err)
			require.NoError(t, sub.Unmarshal(cfg))

			assert.Equal(t, testCase.expect, cfg)
			assert.NoError(t, cfg.(*Config).Validate())
		})
	}
}

func TestConfigValidate(t *testing.T) {
	testCases := []struct {
		name    string
		edit    func(*Config)
		wantErr string
	}{
		{name: "QueueDisabled_Error", edit: func(c *Config) { c.QueueBatchConfig = configoptional.None[exporterhelper.QueueBatchConfig]() }, wantErr: "sending_queue must be enabled"},
		{name: "NegativeMaxTrackedPatterns_Error", edit: func(c *Config) { c.MaxTrackedPatterns = -1 }, wantErr: "max clusters"},
		{name: "DepthTooSmall_Error", edit: func(c *Config) { c.Depth = 1 }, wantErr: "depth"},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			cfg := createDefaultConfig()
			testCase.edit(cfg)

			assert.ErrorContains(t, cfg.Validate(), testCase.wantErr)
		})
	}
}
