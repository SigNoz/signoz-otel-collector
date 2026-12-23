package signozclickhouselogpatternexporter

import (
	"errors"

	"go.opentelemetry.io/collector/config/configoptional"
	"go.opentelemetry.io/collector/config/configretry"
	"go.opentelemetry.io/collector/exporter/exporterhelper"

	"github.com/SigNoz/signoz-otel-collector/exporter/signozclickhouselogpatternexporter/internal/metadata"
)

type Config struct {
	TimeoutConfig    exporterhelper.TimeoutConfig                             `mapstructure:",squash"`
	BackOffConfig    configretry.BackOffConfig                                `mapstructure:"retry_on_failure"`
	QueueBatchConfig configoptional.Optional[exporterhelper.QueueBatchConfig] `mapstructure:"sending_queue"`

	DSN string `mapstructure:"dsn"`
}

func createDefaultConfig() *Config {
	return &Config{
		TimeoutConfig:    exporterhelper.NewDefaultTimeoutConfig(),
		BackOffConfig:    configretry.NewDefaultBackOffConfig(),
		QueueBatchConfig: metadata.NewDefaultSendingQueueConfig(),
		DSN:              "tcp://localhost:9000",
	}
}

func (c *Config) Validate() error {
	if c.DSN == "" {
		return errors.New("dsn must be set")
	}

	return nil
}
