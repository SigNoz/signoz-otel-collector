package signozidgeneratorprocessor

import "fmt"

const (
	timestampField         = "timestamp"
	observedTimestampField = "observed_timestamp"
)

type Config struct {
	Logs LogsConfig `mapstructure:"logs"`
}

// LogsConfig sets the timestamp a ksuid's time part comes from and the attribute it is written to.
// The other timestamp, then the current time, is used when the chosen one is zero.
type LogsConfig struct {
	Timestamp string `mapstructure:"timestamp"`
	Attribute string `mapstructure:"attribute"`
}

func (c *Config) Validate() error {
	switch c.Logs.Timestamp {
	case timestampField, observedTimestampField:
	default:
		return fmt.Errorf("invalid logs.timestamp %q: must be %q or %q", c.Logs.Timestamp, timestampField, observedTimestampField)
	}
	if c.Logs.Attribute == "" {
		return fmt.Errorf("logs.attribute must be set")
	}
	return nil
}
