package signozlogspatternconnector

import (
	"context"
	"errors"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/SigNoz/signoz-otel-collector/connectors/signozlogspatternconnector/internal/metadata"
)

var (
	kindNew     = metric.WithAttributeSet(attribute.NewSet(attribute.String("kind", "new")))
	kindWidened = metric.WithAttributeSet(attribute.NewSet(attribute.String("kind", "widened")))
)

func newTelemetry(settings component.TelemetrySettings, p *logsMiner) (*metadata.TelemetryBuilder, error) {
	builder, err := metadata.NewTelemetryBuilder(settings)
	if err != nil {
		return nil, err
	}
	err = errors.Join(
		builder.RegisterSignozlogspatternconnectorLinesCallback(func(_ context.Context, o metric.Int64Observer) error {
			o.Observe(p.lines.Load())
			return nil
		}),
		builder.RegisterSignozlogspatternconnectorPatternChangesCallback(func(_ context.Context, o metric.Int64Observer) error {
			o.Observe(p.created.Load(), kindNew)
			o.Observe(p.widened.Load(), kindWidened)
			return nil
		}),
		builder.RegisterSignozlogspatternconnectorPatternCountCallback(func(_ context.Context, o metric.Int64Observer) error {
			o.Observe(int64(len(p.miner.Patterns())))
			return nil
		}),
	)
	if err != nil {
		builder.Shutdown()
		return nil, err
	}
	return builder, nil
}
