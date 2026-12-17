package opamp

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/knadh/koanf"
	"github.com/knadh/koanf/parsers/yaml"
	"github.com/knadh/koanf/providers/file"
	"github.com/open-telemetry/opamp-go/protobufs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/confmap"
	"go.opentelemetry.io/collector/service/telemetry/otelconftelemetry"
	"go.uber.org/zap"
)

// copyTestdata copies a testdata file into t.TempDir(), since NewDynamicConfig and config reloads rewrite the file in place.
func copyTestdata(t *testing.T, name string) string {
	t.Helper()
	contents, err := os.ReadFile(filepath.Join("testdata", name))
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), name)
	require.NoError(t, os.WriteFile(path, contents, 0o644))
	return path
}

func newLogger(t *testing.T) *zap.Logger {
	t.Helper()
	logger, err := zap.NewDevelopment()
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}
	return logger
}

func TestNewDynamicConfigInvalidPath(t *testing.T) {
	cnt := 0
	reloadFunc := func(contents []byte) error {
		cnt++
		return nil
	}

	_, err := NewDynamicConfig("./testdata/collector.yaml", reloadFunc, nil)
	assert.ErrorContains(t, err, "no such file or directory")
}

func TestNewDynamicConfig(t *testing.T) {
	cnt := 0
	reloadFunc := func(contents []byte) error {
		cnt++
		return nil
	}

	_, err := NewDynamicConfig(copyTestdata(t, "coll-config-path.yaml"), reloadFunc, nil)
	assert.NoError(t, err)
	assert.Equal(t, 0, cnt)
}

func TestNewAgentConfigManager(t *testing.T) {
	logger := newLogger(t)
	mgr := NewAgentConfigManager(logger)
	assert.NotNil(t, mgr)
}

func TestNewAgentConfigManagerEffectiveConfig(t *testing.T) {
	logger := newLogger(t)
	mgr := NewAgentConfigManager(logger)
	assert.NotNil(t, mgr)

	cnt := 0
	reloadFunc := func(contents []byte) error {
		cnt++
		return nil
	}

	path := copyTestdata(t, "coll-config-path.yaml")
	cfg, err := NewDynamicConfig(path, reloadFunc, nil)
	assert.NoError(t, err)
	assert.Equal(t, 0, cnt)

	mgr.Set(cfg)
	effCfg, err := mgr.CreateEffectiveConfigMsg(nil)
	assert.NoError(t, err)
	assert.NotNil(t, effCfg)
	bytes, err := os.ReadFile(path)
	assert.NoError(t, err)
	assert.Equal(t, effCfg.GetConfigMap().ConfigMap["collector.yaml"].GetContentType(), "text/yaml")
	assert.Equal(t, effCfg.GetConfigMap().ConfigMap["collector.yaml"].Body, bytes)
}

func TestNewDynamicConfigAddsInstanceId(t *testing.T) {
	path := copyTestdata(t, "service-instance-id.yaml")
	_, err := NewDynamicConfig(path, func(contents []byte) error { return nil }, nil)
	assert.NoError(t, err)

	k := loadConfig(t, path)
	assert.Nil(t, k.Get("service::telemetry::resource::service.instance.id"))
	attributes, ok := k.Get("service::telemetry::resource::attributes").([]interface{})
	require.True(t, ok, "service::telemetry::resource::attributes should be set")
	require.Len(t, attributes, 1)
	assert.Equal(t, "service.instance.id", attributes[0].(map[string]interface{})["name"])
	assert.NotEmpty(t, attributes[0].(map[string]interface{})["value"])
	validateTelemetryResource(t, k)
}

func TestUpsertInstanceIDKeepsTheResourceFormat(t *testing.T) {
	tests := []struct {
		name string
		// service::telemetry::resource in the config, as YAML indented under "resource:"
		resource string
		// expected service::telemetry::resource::service.instance.id, "*" for any generated id
		wantLegacyID string
		// expected name=value pairs of service::telemetry::resource::attributes, "*" for any generated id
		wantAttributes []string
	}{
		{
			name:           "empty resource",
			resource:       "{}",
			wantAttributes: []string{"service.instance.id=*"},
		},
		{
			name:           "attributes with an instance id",
			resource:       "\n      attributes:\n        - name: service.instance.id\n          value: test-id",
			wantAttributes: []string{"service.instance.id=test-id"},
		},
		{
			name:           "attributes without an instance id",
			resource:       "\n      attributes:\n        - name: deployment.environment\n          value: prod",
			wantAttributes: []string{"deployment.environment=prod", "service.instance.id=*"},
		},
		{
			name:         "legacy inline attributes",
			resource:     "\n      deployment.environment: prod",
			wantLegacyID: "*",
		},
		{
			name:         "legacy inline instance id",
			resource:     "\n      service.instance.id: test-id",
			wantLegacyID: "test-id",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.yaml")
			config := "service:\n  telemetry:\n    resource: " + tt.resource + "\n"
			require.NoError(t, os.WriteFile(path, []byte(config), 0o644))

			m := &remoteControlledConfig{path: path, logger: zap.NewNop()}
			require.NoError(t, m.UpsertInstanceID())

			k := loadConfig(t, path)
			legacyID := k.String("service::telemetry::resource::service.instance.id")
			switch tt.wantLegacyID {
			case "*":
				assert.NotEmpty(t, legacyID)
			default:
				assert.Equal(t, tt.wantLegacyID, legacyID)
			}

			var attributes []string
			for _, attribute := range k.Slices("service::telemetry::resource::attributes") {
				name, value := attribute.String("name"), attribute.String("value")
				if name == "service.instance.id" && value != "" && slices.Contains(tt.wantAttributes, "service.instance.id=*") {
					value = "*"
				}
				attributes = append(attributes, name+"="+value)
			}
			assert.Equal(t, tt.wantAttributes, attributes)

			validateTelemetryResource(t, k)
		})
	}
}

func loadConfig(t *testing.T, path string) *koanf.Koanf {
	t.Helper()
	k := koanf.New("::")
	require.NoError(t, k.Load(file.Provider(path), yaml.Parser()))
	return k
}

// validateTelemetryResource checks service::telemetry::resource the way the collector does at startup.
func validateTelemetryResource(t *testing.T, k *koanf.Koanf) {
	t.Helper()
	conf, err := confmap.NewFromStringMap(k.Raw()).Sub("service::telemetry")
	require.NoError(t, err)
	cfg := otelconftelemetry.NewFactory().CreateDefaultConfig().(*otelconftelemetry.Config)
	require.NoError(t, conf.Unmarshal(cfg))
	require.NoError(t, cfg.Resource.Validate())
}

func TestNewAgentConfigManagerApply(t *testing.T) {
	logger := newLogger(t)
	mgr := NewAgentConfigManager(logger)
	assert.NotNil(t, mgr)
	mgr.initialConfigReceived = true

	cnt := 0
	reloadFunc := func(contents []byte) error {
		cnt++
		return nil
	}

	cfg, err := NewDynamicConfig(copyTestdata(t, "coll-config-path.yaml"), reloadFunc, nil)
	assert.NoError(t, err)
	assert.Equal(t, 0, cnt)

	mgr.Set(cfg)
	effCfg, err := mgr.CreateEffectiveConfigMsg(nil)
	assert.NoError(t, err)
	assert.NotNil(t, effCfg)

	// Apply the same config again
	changed, err := mgr.Apply(&protobufs.AgentRemoteConfig{
		Config: &protobufs.AgentConfigMap{
			ConfigMap: effCfg.GetConfigMap().ConfigMap,
		},
	})
	assert.NoError(t, err)
	assert.Equal(t, false, changed)
	assert.Equal(t, 0, cnt)

	newContent, err := os.ReadFile("./testdata/coll-config-path-changed.yaml")
	assert.NoError(t, err)
	newEffCfg := &protobufs.AgentRemoteConfig{
		Config: &protobufs.AgentConfigMap{
			ConfigMap: map[string]*protobufs.AgentConfigObject{
				"collector.yaml": {
					ContentType: "text/yaml",
					Body:        newContent,
				},
			},
		},
	}

	// Apply a different config
	changed, err = mgr.Apply(newEffCfg)
	assert.NoError(t, err)
	assert.Equal(t, true, changed)
	assert.Equal(t, 1, cnt)
}
