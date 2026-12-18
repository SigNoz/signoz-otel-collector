package signozlogspatternexporter

import (
	"errors"

	"github.com/SigNoz/baseplate.go/drain3miner"
)

type Config struct {
	DSN          string  `mapstructure:"dsn"`
	Database     string  `mapstructure:"database"`
	Depth        int     `mapstructure:"depth"`
	SimThreshold float64 `mapstructure:"sim_threshold"`
	MaxClusters  int     `mapstructure:"max_clusters"`
}

func createDefaultConfig() *Config {
	return &Config{
		DSN:          "tcp://localhost:9000",
		Database:     "signoz_logs",
		Depth:        4,
		SimThreshold: 0.4,
	}
}

func (c *Config) Validate() error {
	if c.DSN == "" {
		return errors.New("dsn must be set")
	}
	if c.Database == "" {
		return errors.New("database must be set")
	}
	_, err := drain3miner.New(c.minerConfig())
	return err
}

func (c *Config) minerConfig() drain3miner.Config {
	mc := drain3miner.DefaultConfig()
	mc.Drain.Depth = c.Depth
	mc.Drain.SimThreshold = c.SimThreshold
	mc.Drain.MaxClusters = c.MaxClusters
	return mc
}
