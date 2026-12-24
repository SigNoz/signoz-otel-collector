package signozlogpatternconnector

import (
	"context"
	"errors"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/SigNoz/signoz-otel-collector/connectors/signozlogpatternconnector/internal/metadata"
)

var (
	resultCreated = metric.WithAttributeSet(attribute.NewSet(attribute.String("result", "created")))
	resultWidened = metric.WithAttributeSet(attribute.NewSet(attribute.String("result", "widened")))
)

func newTelemetry(settings component.TelemetrySettings, p *logsMiner) (*metadata.TelemetryBuilder, error) {
	builder, err := metadata.NewTelemetryBuilder(settings)
	if err != nil {
		return nil, err
	}

	err = errors.Join(
		builder.RegisterSignozlogpatternPatternChangesCallback(func(_ context.Context, o metric.Int64Observer) error {
			o.Observe(p.created.Load(), resultCreated)
			o.Observe(p.widened.Load(), resultWidened)

			return nil
		}),
		builder.RegisterSignozlogpatternPatternCountCallback(func(_ context.Context, o metric.Int64Observer) error {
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
