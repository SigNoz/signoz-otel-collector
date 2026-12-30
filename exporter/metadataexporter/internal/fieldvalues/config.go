package fieldvalues

import (
	"errors"
	"fmt"
	"time"
)

type Config struct {
	Enabled bool `mapstructure:"enabled"`

	// AsyncInsertBusyTimeout turns on async inserts: the server joins the
	// inserts that arrive in this time into one part per shard. The writer
	// waits for the flush, so an insert of keys takes at least this time.
	// Clusters with more shards need a longer time. 0 sends sync inserts.
	AsyncInsertBusyTimeout time.Duration `mapstructure:"async_insert_busy_timeout"`

	// MetricsIDSetBytes is the size of the set that holds the ids of the
	// metrics of one UTC day: those of the resources, of the metrics of each
	// resource and of the series. The set takes the memory as the ids come,
	// and holds two days. Each id takes 12 bytes of it, and about 36 bytes
	// of the heap for the index of the set. A series or a metric of a
	// resource that is new when four fifths of the set are in use has no
	// rows until the next day.
	MetricsIDSetBytes int `mapstructure:"metrics_id_set_bytes"`

	// LogsIDSetBytes and TracesIDSetBytes are that size for the ids of logs
	// and of traces: those of the resources, of the sets and of the values
	// outside a set. These signals have no bound on new ids. A set that is
	// full drops its oldest ids, and their rows are written again.
	LogsIDSetBytes   int `mapstructure:"logs_id_set_bytes"`
	TracesIDSetBytes int `mapstructure:"traces_id_set_bytes"`
}

func DefaultConfig() Config {
	return Config{
		AsyncInsertBusyTimeout: time.Second,
		MetricsIDSetBytes:      defaultMetricsIDSetBytes,
		LogsIDSetBytes:         minIDSetBytes,
		TracesIDSetBytes:       minIDSetBytes,
	}
}

func (c *Config) Validate() error {
	if c.AsyncInsertBusyTimeout < 0 {
		return errors.New("field_values: async_insert_busy_timeout must be at least 0")
	}
	for _, size := range []struct {
		key   string
		bytes int
	}{
		{"metrics_id_set_bytes", c.MetricsIDSetBytes},
		{"logs_id_set_bytes", c.LogsIDSetBytes},
		{"traces_id_set_bytes", c.TracesIDSetBytes},
	} {
		if size.bytes < minIDSetBytes {
			return fmt.Errorf("field_values: %s must be at least %d", size.key, minIDSetBytes)
		}
	}
	return nil
}
