package signozforwardconnector

import (
	"errors"

	"go.opentelemetry.io/collector/config/configoptional"
	"go.opentelemetry.io/collector/config/configretry"
	"go.opentelemetry.io/collector/exporter/exporterhelper"
)

// Config has an exporter's sending settings and defaults; "sending" hands a
// batch to the next pipeline.
type Config struct {
	exporterhelper.TimeoutConfig `mapstructure:",squash"`
	configretry.BackOffConfig    `mapstructure:"retry_on_failure"`
	// QueueBatchConfig holds batches until the next pipeline has finished
	// with them; a batch being handed on still counts. Batches that don't fit
	// are dropped.
	QueueBatchConfig configoptional.Optional[exporterhelper.QueueBatchConfig] `mapstructure:"sending_queue"`
}

func createDefaultConfig() *Config {
	return &Config{
		TimeoutConfig:    exporterhelper.NewDefaultTimeoutConfig(),
		BackOffConfig:    configretry.NewDefaultBackOffConfig(),
		QueueBatchConfig: configoptional.Some(exporterhelper.NewDefaultQueueConfig()),
	}
}

func (c *Config) Validate() error {
	if !c.QueueBatchConfig.HasValue() {
		return errors.New("sending_queue must be enabled")
	}
	return nil
}
