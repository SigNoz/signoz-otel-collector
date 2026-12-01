package signozjsonvaluenormalizerprocessor

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/confmap"
	"go.opentelemetry.io/collector/confmap/confmaptest"
)

func withDefaults(mutate func(*Config)) Config {
	cfg := createDefaultConfig().(*Config)
	mutate(cfg)
	return *cfg
}

func TestLoadConfig(t *testing.T) {
	cm, err := confmaptest.LoadConf(filepath.Join("testdata", "config.yaml"))
	require.NoError(t, err)
	factory := NewFactory()

	testCases := []struct {
		name      string
		id        component.ID
		expected  Config
		expectErr bool
	}{
		{name: "Default", id: component.NewID(factory.Type()), expected: withDefaults(func(*Config) {})},
		{name: "LogsBodyOnly_TracesDefault", id: component.NewIDWithName(factory.Type(), "logs_body_only"), expected: withDefaults(func(c *Config) { c.Logs.Fields = []Field{FieldBody} })},
		{name: "TracesScopeOnly_LogsDefault", id: component.NewIDWithName(factory.Type(), "traces_scope_only"), expected: withDefaults(func(c *Config) { c.Traces.Fields = []Field{FieldScope} })},
		{
			name: "EmptyLists_KeptEmpty",
			id:   component.NewIDWithName(factory.Type(), "none"),
			expected: withDefaults(func(c *Config) {
				c.Logs.Fields = []Field{}
				c.Traces.Fields = []Field{}
			}),
		},
		{name: "LogsScope_Rejected", id: component.NewIDWithName(factory.Type(), "logs_scope"), expectErr: true},
		{name: "TracesBody_Rejected", id: component.NewIDWithName(factory.Type(), "traces_body"), expectErr: true},
		{name: "UnknownKey_Rejected", id: component.NewIDWithName(factory.Type(), "unknown"), expectErr: true},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			cfg := factory.CreateDefaultConfig()
			sub, err := cm.Sub(testCase.id.String())
			require.NoError(t, err)
			if testCase.expectErr {
				if err := sub.Unmarshal(cfg); err == nil {
					assert.Error(t, confmap.Validate(cfg))
				}
				return
			}
			require.NoError(t, sub.Unmarshal(cfg))
			require.NoError(t, confmap.Validate(cfg))
			assert.Equal(t, testCase.expected, *cfg.(*Config))
		})
	}
}
