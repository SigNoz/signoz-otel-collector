package changes

import (
	"errors"
	"time"
)

type Config struct {
	Enabled bool `mapstructure:"enabled"`

	// ResourceLabelKeys are the resource attributes copied into the labels of a row, next to the service name, environment and version.
	ResourceLabelKeys []string `mapstructure:"resource_label_keys"`

	// MaxPast and MaxFuture bound the timestamp of a pushed row around the time of the collector. A timestamp outside them is replaced by the time of the collector.
	MaxPast   time.Duration `mapstructure:"max_past"`
	MaxFuture time.Duration `mapstructure:"max_future"`

	// MaxVersionsPerDay is the count of versions of one service and environment that get detected rows in a UTC day. Later versions of the day have no row.
	MaxVersionsPerDay int `mapstructure:"max_versions_per_day"`
}

func DefaultConfig() Config {
	return Config{
		ResourceLabelKeys: DefaultResourceLabelKeys,
		MaxPast:           24 * time.Hour,
		MaxFuture:         10 * time.Minute,
		MaxVersionsPerDay: 100,
	}
}

func (c Config) Validate() error {
	if c.MaxPast <= 0 {
		return errors.New("changes::max_past must be positive")
	}
	if c.MaxFuture <= 0 {
		return errors.New("changes::max_future must be positive")
	}
	if c.MaxVersionsPerDay <= 0 {
		return errors.New("changes::max_versions_per_day must be positive")
	}
	return nil
}
