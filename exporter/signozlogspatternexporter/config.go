package signozlogspatternexporter

import "errors"

type Config struct {
	DSN      string `mapstructure:"dsn"`
	Database string `mapstructure:"database"`
}

func createDefaultConfig() *Config {
	return &Config{
		DSN:      "tcp://localhost:9000",
		Database: "signoz_logs",
	}
}

func (c *Config) Validate() error {
	if c.DSN == "" {
		return errors.New("dsn must be set")
	}
	if c.Database == "" {
		return errors.New("database must be set")
	}
	return nil
}
