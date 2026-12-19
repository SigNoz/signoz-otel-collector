package signozlogspatternprocessor

import (
	"fmt"

	"github.com/SigNoz/baseplate.go/drain3miner"
)

type Config struct {
	// Instance names this collector in the pending queue; defaults to the
	// hostname. The exporter must use the same name.
	Instance string `mapstructure:"instance"`

	Depth        int     `mapstructure:"depth"`
	SimThreshold float64 `mapstructure:"sim_threshold"`
	MaxClusters  int     `mapstructure:"max_clusters"`

	// WidenLocal lets local logs create and widen patterns, for running
	// without the receiver (V0).
	WidenLocal bool `mapstructure:"widen_local"`
	// SnapshotEvery is the number of windows between tree snapshots.
	SnapshotEvery int `mapstructure:"snapshot_every"`
}

func createDefaultConfig() *Config {
	return &Config{
		Depth:         4,
		SimThreshold:  0.4,
		SnapshotEvery: 360,
	}
}

func (c *Config) Validate() error {
	if c.SnapshotEvery < 1 {
		return fmt.Errorf("snapshot_every %d must be at least 1", c.SnapshotEvery)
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
