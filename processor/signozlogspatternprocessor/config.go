package signozlogspatternprocessor

import (
	"errors"
	"time"

	"github.com/SigNoz/baseplate.go/drain3miner"
	"go.opentelemetry.io/collector/component"
)

type Config struct {
	Depth        int     `mapstructure:"depth"`
	SimThreshold float64 `mapstructure:"sim_threshold"`
	MaxClusters  int     `mapstructure:"max_clusters"`
	// State names the extension that keeps the processor's tree: loaded at
	// start, saved every SnapshotInterval and at shutdown. Unset keeps nothing.
	State *component.ID `mapstructure:"state"`
	// SnapshotInterval is how often the tree is saved. 0 saves only at shutdown.
	SnapshotInterval time.Duration `mapstructure:"snapshot_interval"`
}

func createDefaultConfig() *Config {
	return &Config{
		Depth:            4,
		SimThreshold:     0.4,
		SnapshotInterval: 10 * time.Minute,
	}
}

func (c *Config) Validate() error {
	if c.SnapshotInterval < 0 {
		return errors.New("snapshot_interval must not be negative")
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
