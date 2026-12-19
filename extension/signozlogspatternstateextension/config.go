package signozlogspatternstateextension

import (
	"errors"
	"time"
)

type Config struct {
	DSN      string `mapstructure:"dsn"`
	Database string `mapstructure:"database"`
	// Lookback is how old a snapshot may be and still be loaded.
	Lookback time.Duration `mapstructure:"lookback"`
	// Timeout bounds each save and the read at start.
	Timeout time.Duration `mapstructure:"timeout"`
}

func (cfg *Config) Validate() error {
	if cfg.DSN == "" {
		return errors.New("dsn must be specified")
	}
	if cfg.Database == "" {
		return errors.New("database must be specified")
	}
	if cfg.Lookback <= 0 {
		return errors.New("lookback must be positive")
	}
	if cfg.Timeout <= 0 {
		return errors.New("timeout must be positive")
	}
	return nil
}
