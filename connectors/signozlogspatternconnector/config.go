package signozlogspatternconnector

import (
	"errors"

	"github.com/SigNoz/baseplate.go/drain3miner"
	"go.opentelemetry.io/collector/config/configoptional"
	"go.opentelemetry.io/collector/config/configretry"
	"go.opentelemetry.io/collector/exporter/exporterhelper"
)

// Config has the miner's settings and an exporter's sending settings and
// defaults; "sending" mines a batch and hands its rows to the next pipeline.
// The timeout is off by default, so it doesn't cap the next pipeline's own.
type Config struct {
	Depth              int     `mapstructure:"depth"`
	SimThreshold       float64 `mapstructure:"sim_threshold"`
	MaxTrackedPatterns int     `mapstructure:"max_tracked_patterns"`

	exporterhelper.TimeoutConfig `mapstructure:",squash"`
	configretry.BackOffConfig    `mapstructure:"retry_on_failure"`
	// QueueBatchConfig holds batches until they are mined and the next
	// pipeline has finished with their rows; a batch being handed on still
	// counts. Batches that don't fit are dropped.
	QueueBatchConfig configoptional.Optional[exporterhelper.QueueBatchConfig] `mapstructure:"sending_queue"`

	// prevent unkeyed literal initialization
	_ struct{}
}

func createDefaultConfig() *Config {
	return &Config{
		Depth:              4,
		SimThreshold:       0.4,
		MaxTrackedPatterns: 10000,
		TimeoutConfig:      exporterhelper.TimeoutConfig{},
		BackOffConfig:      configretry.NewDefaultBackOffConfig(),
		QueueBatchConfig:   configoptional.Some(exporterhelper.NewDefaultQueueConfig()),
	}
}

func (c *Config) Validate() error {
	if !c.QueueBatchConfig.HasValue() {
		return errors.New("sending_queue must be enabled")
	}
	_, err := drain3miner.New(c.minerConfig())
	return err
}

func (c *Config) minerConfig() drain3miner.Config {
	mc := drain3miner.DefaultConfig()
	mc.Drain.Depth = c.Depth
	mc.Drain.SimThreshold = c.SimThreshold
	mc.Drain.MaxClusters = c.MaxTrackedPatterns
	return mc
}
