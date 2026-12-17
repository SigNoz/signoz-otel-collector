package signozlogspatternconnector

import "fmt"

type Config struct {
	// QueueSize caps the logs waiting to be mined; logs over it get no pattern.
	QueueSize int `mapstructure:"queue_size"`
}

func createDefaultConfig() *Config {
	return &Config{QueueSize: 100_000}
}

func (c *Config) Validate() error {
	if c.QueueSize < 1 {
		return fmt.Errorf("queue_size %d must be at least 1", c.QueueSize)
	}
	return nil
}
