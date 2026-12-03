package fieldvalues

import (
	"context"
	"sync/atomic"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/SigNoz/signoz-otel-collector/exporter/metadataexporter/internal/metadata"
)

type telemetry struct {
	builder *metadata.TelemetryBuilder
	attrs   metric.MeasurementOption

	// keysKnown and keysPending are read by the callback of the key count.
	keysKnown   atomic.Int64
	keysPending atomic.Int64
}

func newTelemetry(set component.TelemetrySettings, signal, source string) (*telemetry, error) {
	builder, err := metadata.NewTelemetryBuilder(set)
	if err != nil {
		return nil, err
	}
	signalAttr, sourceAttr := attribute.String("signal", signal), attribute.String("source", source)
	t := &telemetry{
		builder: builder,
		attrs:   metric.WithAttributeSet(attribute.NewSet(signalAttr, sourceAttr)),
	}
	written := metric.WithAttributeSet(attribute.NewSet(signalAttr, sourceAttr, attribute.String("state", "written")))
	waiting := metric.WithAttributeSet(attribute.NewSet(signalAttr, sourceAttr, attribute.String("state", "waiting")))
	err = builder.RegisterMetadataexporterFieldKeyCountCallback(func(_ context.Context, o metric.Int64Observer) error {
		o.Observe(t.keysKnown.Load(), written)
		o.Observe(t.keysPending.Load(), waiting)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return t, nil
}
