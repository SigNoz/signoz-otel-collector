package signozlogspatternreceiver

import (
	"errors"
	"fmt"
	"time"
)

const tableWindow = 10 * time.Second

type Config struct {
	DSN      string `mapstructure:"dsn"`
	Database string `mapstructure:"database"`
	// A window of the pending queue is read Grace after it ends.
	Grace time.Duration `mapstructure:"grace"`
}

func createDefaultConfig() *Config {
	return &Config{
		DSN:      "tcp://localhost:9000",
		Database: "signoz_logs",
		Grace:    30 * time.Second,
	}
}

func (c *Config) Validate() error {
	if c.DSN == "" {
		return errors.New("dsn must be set")
	}
	if c.Database == "" {
		return errors.New("database must be set")
	}
	if minGrace := 2 * replicaDelaySec * time.Second; c.Grace < minGrace || c.Grace%time.Second != 0 {
		return fmt.Errorf("grace %s must be a whole number of seconds, %s or more", c.Grace, minGrace)
	}
	return nil
}
