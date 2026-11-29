package fieldvalues

import (
	"errors"
	"time"
)

// Config is the field_values section of the metadata exporter.
type Config struct {
	Enabled bool `mapstructure:"enabled"`
	// Source is the space inside the signal, such as "audit" for logs. It is
	// empty for the default space.
	Source string `mapstructure:"source"`

	// AsyncInsertBusyTimeout turns on async inserts: the server joins the
	// inserts that arrive in this time into one part per shard. The writer
	// waits for the flush, so an insert of keys takes at least this time.
	// Clusters with more shards need a longer time. 0 sends sync inserts.
	AsyncInsertBusyTimeout time.Duration `mapstructure:"async_insert_busy_timeout"`
}

func DefaultConfig() Config {
	return Config{
		AsyncInsertBusyTimeout: time.Second,
	}
}

func (c *Config) Validate() error {
	if c.AsyncInsertBusyTimeout < 0 {
		return errors.New("field_values: async_insert_busy_timeout must be at least 0")
	}
	return nil
}
