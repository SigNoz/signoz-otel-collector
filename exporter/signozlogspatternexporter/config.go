package signozlogspatternexporter

import (
	"errors"
	"time"
)

type Config struct {
	DSN      string `mapstructure:"dsn"`
	Database string `mapstructure:"database"`
	// Instance names this collector on its departure record; defaults to the
	// hostname and must match the processor's.
	Instance string `mapstructure:"instance"`
	// RecordTimeout bounds a pending queue insert; it must stay well under
	// the receiver's grace, or a record can land after its window was read.
	RecordTimeout time.Duration `mapstructure:"record_timeout"`
}

func createDefaultConfig() *Config {
	return &Config{
		DSN:           "tcp://localhost:9000",
		Database:      "signoz_logs",
		RecordTimeout: 15 * time.Second,
	}
}

func (c *Config) Validate() error {
	if c.DSN == "" {
		return errors.New("dsn must be set")
	}
	if c.Database == "" {
		return errors.New("database must be set")
	}
	if c.RecordTimeout <= 0 {
		return errors.New("record_timeout must be positive")
	}
	return nil
}
