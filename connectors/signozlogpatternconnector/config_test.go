package signozlogpatternconnector

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/confmap"
	"go.opentelemetry.io/collector/confmap/confmaptest"

	"github.com/SigNoz/signoz-otel-collector/connectors/signozlogpatternconnector/internal/metadata"
)

func TestLoadConfig(t *testing.T) {
	custom := createDefaultConfig()
	custom.Drain.Depth = 5
	custom.Drain.SimThreshold = 0.5
	custom.Drain.MaxTrackedPatterns = 2000
	custom.QueueBatchConfig.QueueSize = 500
	custom.QueueBatchConfig.NumConsumers = 4

	testCases := []struct {
		name   string
		expect *Config
	}{
		{name: "DefaultConfig", expect: createDefaultConfig()},
		{name: "Custom", expect: custom},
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

func TestLoadConfig_DisableQueue_Error(t *testing.T) {
	cm := confmap.NewFromStringMap(map[string]any{"sending_queue": map[string]any{"enabled": false}})

	assert.ErrorContains(t, cm.Unmarshal(NewFactory().CreateDefaultConfig()), "enabled")
}

func TestConfigValidate(t *testing.T) {
	testCases := []struct {
		name    string
		edit    func(*Config)
		wantErr string
	}{
		{name: "UnknownAlgorithm_Error", edit: func(c *Config) { c.Algorithm = "spell" }, wantErr: `algorithm "spell" is invalid`},
		{name: "EmptyAlgorithm_Error", edit: func(c *Config) { c.Algorithm = "" }, wantErr: `algorithm "" is invalid`},
		{name: "NegativeMaxTrackedPatterns_Error", edit: func(c *Config) { c.Drain.MaxTrackedPatterns = -1 }, wantErr: "max clusters"},
		{name: "DepthTooSmall_Error", edit: func(c *Config) { c.Drain.Depth = 1 }, wantErr: "depth"},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			cfg := createDefaultConfig()
			testCase.edit(cfg)

			assert.ErrorContains(t, cfg.Validate(), testCase.wantErr)
		})
	}
}
