package signoztemplateminerprocessor

import (
	"errors"
	"fmt"
	"time"

	"github.com/SigNoz/baseplate.go/drain3miner"
)

type Config struct {
	DSN      string `mapstructure:"dsn"`
	Database string `mapstructure:"database"`
	// Instance names this collector's records; defaults to the hostname.
	Instance string `mapstructure:"instance"`

	Depth        int     `mapstructure:"depth"`
	SimThreshold float64 `mapstructure:"sim_threshold"`
	MaxClusters  int     `mapstructure:"max_clusters"`

	// Window is the length of a record window and how often records are
	// flushed; a window closes Grace after it ends.
	Window time.Duration `mapstructure:"window"`
	Grace  time.Duration `mapstructure:"grace"`
	// MaxHeld caps the lines waiting for their window to close; lines over
	// it keep their provisional pattern ID.
	MaxHeld int `mapstructure:"max_held"`
	// SnapshotEvery is the number of windows between canonical tree snapshots.
	SnapshotEvery int  `mapstructure:"snapshot_every"`
	CreateTables  bool `mapstructure:"create_tables"`
}

func createDefaultConfig() *Config {
	return &Config{
		DSN:           "tcp://localhost:9000",
		Database:      "signoz_logs",
		Depth:         4,
		SimThreshold:  0.4,
		Window:        10 * time.Second,
		Grace:         30 * time.Second,
		MaxHeld:       200_000,
		SnapshotEvery: 360,
		CreateTables:  true,
	}
}

func (c *Config) Validate() error {
	if c.DSN == "" {
		return errors.New("dsn must be set")
	}
	if c.Database == "" {
		return errors.New("database must be set")
	}
	if c.Window < time.Second || c.Window%time.Second != 0 {
		return fmt.Errorf("window %s must be a whole number of seconds, at least 1s", c.Window)
	}
	if c.Grace < 0 || c.Grace%time.Second != 0 {
		return fmt.Errorf("grace %s must be a whole number of seconds, 0 or more", c.Grace)
	}
	if c.MaxHeld < 0 {
		return fmt.Errorf("max_held %d must be 0 or more", c.MaxHeld)
	}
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
