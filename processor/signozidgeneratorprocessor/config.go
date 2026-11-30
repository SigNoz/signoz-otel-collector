package signozidgeneratorprocessor

import "fmt"

type Timestamp string

const (
	TimestampTimestamp         Timestamp = "timestamp"
	TimestampObservedTimestamp Timestamp = "observed_timestamp"
)

type Config struct {
	Logs LogsConfig `mapstructure:"logs"`
}

// LogsConfig sets the timestamp a ksuid's time part comes from and the attribute it is written to.
// The other timestamp, then the current time, is used when the chosen one is zero.
type LogsConfig struct {
	Timestamp Timestamp `mapstructure:"timestamp"`
	Attribute string    `mapstructure:"attribute"`
}

func (c *Config) Validate() error {
	switch c.Logs.Timestamp {
	case TimestampTimestamp, TimestampObservedTimestamp:
	default:
		return fmt.Errorf("invalid logs.timestamp %q: must be %q or %q", c.Logs.Timestamp, TimestampTimestamp, TimestampObservedTimestamp)
	}
	if c.Logs.Attribute == "" {
		return fmt.Errorf("logs.attribute must be set")
	}
	return nil
}
