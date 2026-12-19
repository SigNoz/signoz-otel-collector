package signozlogspatternstateextension

import (
	"context"
	"fmt"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/extension"

	"github.com/SigNoz/signoz-otel-collector/extension/signozlogspatternstateextension/internal/metadata"
)

func NewFactory() extension.Factory {
	return extension.NewFactory(
		metadata.Type,
		createDefaultConfig,
		createExtension,
		metadata.ExtensionStability,
	)
}

func createDefaultConfig() component.Config {
	return &Config{
		DSN:      "tcp://localhost:9000",
		Database: "signoz_logs",
		Lookback: time.Hour,
		Timeout:  30 * time.Second,
	}
}

func createExtension(_ context.Context, _ extension.Settings, cfg component.Config) (extension.Extension, error) {
	c, ok := cfg.(*Config)
	if !ok {
		return nil, fmt.Errorf("invalid configuration type %T for %s extension", cfg, metadata.Type)
	}
	opts, err := clickhouse.ParseDSN(c.DSN)
	if err != nil {
		return nil, err
	}
	conn, err := clickhouse.Open(opts)
	if err != nil {
		return nil, err
	}
	return &stateExtension{cfg: c, conn: conn}, nil
}
