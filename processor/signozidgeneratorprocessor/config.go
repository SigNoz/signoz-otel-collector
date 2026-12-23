package signozidgeneratorprocessor

import "fmt"

type Config struct {
	Logs LogsConfig `mapstructure:"logs"`
}

// LogsConfig sets the attribute a log's ksuid is written to. Its time part is
// the log's timestamp, else its observed timestamp, else the current time.
type LogsConfig struct {
	Attribute string `mapstructure:"attribute"`
}

func (c *Config) Validate() error {
	if c.Logs.Attribute == "" {
		return fmt.Errorf("logs.attribute must be set")
	}
	return nil
}
