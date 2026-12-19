package signozlogspatternprocessor

import (
	"context"
	"errors"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/SigNoz/signoz-otel-collector/processor/signozlogspatternprocessor/internal/metadata"
)

var (
	kindNew     = metric.WithAttributeSet(attribute.NewSet(attribute.String("kind", "new")))
	kindWidened = metric.WithAttributeSet(attribute.NewSet(attribute.String("kind", "widened")))
)

func newTelemetry(settings component.TelemetrySettings, p *logsProcessor) (*metadata.TelemetryBuilder, error) {
	builder, err := metadata.NewTelemetryBuilder(settings)
	if err != nil {
		return nil, err
	}
	err = errors.Join(
		builder.RegisterSignozlogspatternprocessorLinesCallback(func(_ context.Context, o metric.Int64Observer) error {
			o.Observe(p.lines.Load())
			return nil
		}),
		builder.RegisterSignozlogspatternprocessorPatternChangesCallback(func(_ context.Context, o metric.Int64Observer) error {
			o.Observe(p.created.Load(), kindNew)
			o.Observe(p.widened.Load(), kindWidened)
			return nil
		}),
		builder.RegisterSignozlogspatternprocessorPatternCountCallback(func(_ context.Context, o metric.Int64Observer) error {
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
