package signozlogpatternexporter

import (
	"errors"

	"go.opentelemetry.io/collector/exporter/exporterhelper"
)

type Config struct {
	exporterhelper.TimeoutConfig `mapstructure:",squash"`

	DSN string `mapstructure:"dsn"`
}

func createDefaultConfig() *Config {
	return &Config{
		TimeoutConfig: exporterhelper.NewDefaultTimeoutConfig(),
		DSN:           "tcp://localhost:9000",
	}
}

func (c *Config) Validate() error {
	if c.DSN == "" {
		return errors.New("dsn must be set")
	}

	return nil
}
