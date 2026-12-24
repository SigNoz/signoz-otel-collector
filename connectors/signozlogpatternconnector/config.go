package signozlogpatternconnector

import (
	"fmt"

	"github.com/SigNoz/baseplate.go/drain3miner"
	"go.opentelemetry.io/collector/exporter/exporterhelper"
)

type Algorithm string

const AlgorithmDrain Algorithm = "drain"

type Config struct {
	Algorithm        Algorithm                       `mapstructure:"algorithm"`
	Drain            DrainConfig                     `mapstructure:"drain"`
	QueueBatchConfig exporterhelper.QueueBatchConfig `mapstructure:"sending_queue"`

	// prevent unkeyed literal initialization
	_ struct{}
}

type DrainConfig struct {
	Depth              int     `mapstructure:"depth"`
	SimThreshold       float64 `mapstructure:"sim_threshold"`
	MaxTrackedPatterns int     `mapstructure:"max_tracked_patterns"`

	// prevent unkeyed literal initialization
	_ struct{}
}

func createDefaultConfig() *Config {
	return &Config{
		Algorithm: AlgorithmDrain,
		Drain: DrainConfig{
			Depth:              4,
			SimThreshold:       0.4,
			MaxTrackedPatterns: 10000,
		},
		QueueBatchConfig: exporterhelper.NewDefaultQueueConfig(),
	}
}

func (c *Config) Validate() error {
	if c.Algorithm != AlgorithmDrain {
		return fmt.Errorf("algorithm %q is invalid, expected %q", c.Algorithm, AlgorithmDrain)
	}

	_, err := drain3miner.New(c.minerConfig())

	return err
}

func (c *Config) minerConfig() drain3miner.Config {
	mc := drain3miner.DefaultConfig()
	mc.Drain.Depth = c.Drain.Depth
	mc.Drain.SimThreshold = c.Drain.SimThreshold
	mc.Drain.MaxClusters = c.Drain.MaxTrackedPatterns

	return mc
}
