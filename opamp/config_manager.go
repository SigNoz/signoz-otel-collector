package opamp

import (
	"bytes"
	"fmt"
	"os"

	"github.com/google/uuid"
	"github.com/knadh/koanf"
	"github.com/knadh/koanf/parsers/yaml"
	"github.com/knadh/koanf/providers/file"
	"github.com/open-telemetry/opamp-go/protobufs"
	"go.uber.org/zap"
)

const collectorConfigKey = "collector.yaml"

// agentConfigManager is responsible for managing the agent configuration
// It is responsible for:
// 1. Reading the agent configuration from the file
// 2. Reloading the agent configuration when the file changes
// 3. Providing the current agent configuration to the Opamp client
type agentConfigManager struct {
	agentConfig           *remoteControlledConfig
	logger                *zap.Logger
	initialConfigReceived bool
}

type reloadFunc func([]byte) error

type remoteControlledConfig struct {
	path        string     // path to the agent config file
	reloader    reloadFunc // function to reload the agent config
	currentHash []byte     // hash of the current agent config, used to determine if the config has changed
	logger      *zap.Logger
}

func NewDynamicConfig(configPath string, reloader reloadFunc, logger *zap.Logger) (*remoteControlledConfig, error) {
	if logger == nil {
		logger = zap.NewNop()
	}
	remoteControlledConfig := &remoteControlledConfig{
		path:     configPath,
		reloader: reloader,
		logger:   logger.Named("dynamic-config"),
	}

	err := remoteControlledConfig.UpsertInstanceID()

	if err != nil {
		return nil, fmt.Errorf("failed to upsert instance id %w", err)
	}

	if err := remoteControlledConfig.UpdateCurrentHash(); err != nil {
		return nil, fmt.Errorf("failed to compute hash for the current config %w", err)
	}

	return remoteControlledConfig, nil
}

const (
	telemetryResourceKey       = "service::telemetry::resource"
	telemetryResourceAttrsKey  = telemetryResourceKey + "::attributes"
	serviceInstanceIDAttribute = "service.instance.id"
)

// nonLegacyResourceKeys are the keys of service::telemetry::resource that are not
// legacy inline attributes.
var nonLegacyResourceKeys = map[string]bool{
	"attributes":            true,
	"attributes_list":       true,
	"schema_url":            true,
	"detection/development": true,
}

// UpsertInstanceID adds a unique instance id to the config file if it is not present.
//
// The collector rejects a config that sets both resource::attributes and legacy
// inline resource attributes, so the id is added in the format the config already
// uses: inline if it has legacy inline attributes, under resource::attributes otherwise.
func (m *remoteControlledConfig) UpsertInstanceID() error {
	k := koanf.New("::")
	// Parse the config file
	if err := k.Load(file.Provider(m.path), yaml.Parser()); err != nil {
		return fmt.Errorf("failed to parse config file %s: %w", m.path, err)
	}

	resource, _ := k.Get(telemetryResourceKey).(map[string]interface{})
	attributes, _ := resource["attributes"].([]interface{})
	hasLegacyAttributes := false
	for key := range resource {
		if !nonLegacyResourceKeys[key] {
			hasLegacyAttributes = true
		}
	}

	instanceID := k.String(telemetryResourceKey + "::" + serviceInstanceIDAttribute)
	if instanceID == "" {
		instanceID = instanceIDFromAttributes(attributes)
	}
	if instanceID == "" {
		instanceID = uuid.New().String()
		if hasLegacyAttributes {
			if err := k.Set(telemetryResourceKey+"::"+serviceInstanceIDAttribute, instanceID); err != nil {
				return fmt.Errorf("failed to set service instance id: %w", err)
			}
		} else {
			attributes = append(attributes, map[string]interface{}{
				"name":  serviceInstanceIDAttribute,
				"value": instanceID,
			})
			if err := k.Set(telemetryResourceAttrsKey, attributes); err != nil {
				return fmt.Errorf("failed to set service instance id: %w", err)
			}
		}
	}

	bytes, err := k.Marshal(yaml.Parser())
	if err != nil {
		return fmt.Errorf("failed to marshal config: %w", err)
	}
	if err := os.WriteFile(m.path, bytes, 0644); err != nil {
		return fmt.Errorf("failed to write config file %s: %w", m.path, err)
	}
	m.logger.Info("Added instance id to config file", zap.String("instance_id", instanceID))
	return nil
}

// instanceIDFromAttributes returns the value of service.instance.id in resource::attributes, if any.
func instanceIDFromAttributes(attributes []interface{}) string {
	for _, attribute := range attributes {
		attr, ok := attribute.(map[string]interface{})
		if !ok || attr["name"] != serviceInstanceIDAttribute {
			continue
		}
		if value, ok := attr["value"].(string); ok {
			return value
		}
	}
	return ""
}

func (m *remoteControlledConfig) UpdateCurrentHash() error {
	contents, err := os.ReadFile(m.path)
	if err != nil {
		m.currentHash = fileHash([]byte{})
		return fmt.Errorf("failed to read config file %s: %w", m.path, err)
	}
	m.currentHash = fileHash(contents)
	return nil
}

func NewAgentConfigManager(logger *zap.Logger) *agentConfigManager {
	if logger == nil {
		logger = zap.NewNop()
	}
	return &agentConfigManager{
		logger: logger.Named("agent-config-manager"),
	}
}

func (a *agentConfigManager) Set(remoteControlledConfig *remoteControlledConfig) {
	a.agentConfig = remoteControlledConfig
}

// createEffectiveConfigMsg creates a protobuf message that contains the effective config.
func (a *agentConfigManager) CreateEffectiveConfigMsg(override []byte) (*protobufs.EffectiveConfig, error) {
	agentConfigFile := &protobufs.AgentConfigObject{
		ContentType: "text/yaml",
	}

	var err error
	if override != nil {
		agentConfigFile.Body = override
	} else {
		agentConfigFile.Body, err = os.ReadFile(a.agentConfig.path)
		if err != nil {
			return nil, fmt.Errorf("error reading config file %s: %w", a.agentConfig.path, err)
		}
	}

	return &protobufs.EffectiveConfig{
		ConfigMap: &protobufs.AgentConfigMap{
			ConfigMap: map[string]*protobufs.AgentConfigObject{
				collectorConfigKey: agentConfigFile,
			},
		},
	}, nil
}

// Apply applies the remote configuration to the agent.
// By comparing the current hash with the hash in the remote configuration,
// it determines if the configuration has changed.
// If the configuration has changed, it reloads the configuration and returns true.
// If the configuration has not changed, it returns false.
// If there is an error, it returns an error.
// The caller is responsible for sending the updated configuration to the Opamp server.
func (a *agentConfigManager) Apply(remoteConfig *protobufs.AgentRemoteConfig) (bool, error) {
	remoteConfigMap := remoteConfig.GetConfig().GetConfigMap()

	if remoteConfigMap == nil {
		a.logger.Debug("No remote config received")
		return false, nil
	}

	remoteCollectorConfig, ok := remoteConfigMap[collectorConfigKey]

	if !ok {
		a.logger.Info("No remote collector config found with key", zap.String("key", collectorConfigKey))
		return false, nil
	}

	return a.applyRemoteConfig(a.agentConfig, remoteCollectorConfig.GetBody())
}

// applyRemoteConfig applies the remote config to the agent.
func (a *agentConfigManager) applyRemoteConfig(currentConfig *remoteControlledConfig, newContents []byte) (changed bool, err error) {
	newConfigHash := fileHash(newContents)

	// Always reload the config if this is the first config received.
	if a.initialConfigReceived && bytes.Equal(currentConfig.currentHash, newConfigHash) {
		a.logger.Info("Config has not changed")
		return false, nil
	}

	a.logger.Info("Config has changed, reloading", zap.String("path", currentConfig.path))
	err = currentConfig.reloader(newContents)
	if err != nil {
		return false, fmt.Errorf("failed to reload config: %s: %w", currentConfig.path, err)
	}

	err = currentConfig.UpdateCurrentHash()
	if err != nil {
		err = fmt.Errorf("failed hash compute for config %s: %w", currentConfig.path, err)
		return true, err
	}

	if !a.initialConfigReceived {
		a.initialConfigReceived = true
	}

	return true, nil
}
