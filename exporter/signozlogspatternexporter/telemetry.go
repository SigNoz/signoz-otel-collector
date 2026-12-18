package signozlogspatternexporter

import (
	"context"
	"errors"
	"sync/atomic"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/SigNoz/signoz-otel-collector/exporter/signozlogspatternexporter/internal/metadata"
)

const (
	kindMapping = iota
	kindTemplate
	kindEvolution
	kindCount
)

const (
	resultWritten = iota
	resultFailed
	resultCount
)

var (
	changeNew     = metric.WithAttributeSet(attribute.NewSet(attribute.String("kind", "new")))
	changeWidened = metric.WithAttributeSet(attribute.NewSet(attribute.String("kind", "widened")))

	kindNames   = [kindCount]string{"mapping", "template", "evolution"}
	resultNames = [resultCount]string{"written", "failed"}
)

type rowCounts [kindCount][resultCount]atomic.Int64

func newTelemetry(settings component.TelemetrySettings, e *logsExporter) (*metadata.TelemetryBuilder, error) {
	builder, err := metadata.NewTelemetryBuilder(settings)
	if err != nil {
		return nil, err
	}
	var rowAttrs [kindCount][resultCount]metric.MeasurementOption
	for k := range kindCount {
		for r := range resultCount {
			rowAttrs[k][r] = metric.WithAttributeSet(attribute.NewSet(attribute.String("kind", kindNames[k]), attribute.String("result", resultNames[r])))
		}
	}
	err = errors.Join(
		builder.RegisterSignozlogspatternexporterLinesCallback(func(_ context.Context, o metric.Int64Observer) error {
			o.Observe(e.lines.Load())
			return nil
		}),
		builder.RegisterSignozlogspatternexporterPatternChangesCallback(func(_ context.Context, o metric.Int64Observer) error {
			o.Observe(e.created.Load(), changeNew)
			o.Observe(e.widened.Load(), changeWidened)
			return nil
		}),
		builder.RegisterSignozlogspatternexporterPatternCountCallback(func(_ context.Context, o metric.Int64Observer) error {
			o.Observe(int64(len(e.miner.Patterns())))
			return nil
		}),
		builder.RegisterSignozlogspatternexporterRowsCallback(func(_ context.Context, o metric.Int64Observer) error {
			for k := range kindCount {
				for r := range resultCount {
					o.Observe(e.rows[k][r].Load(), rowAttrs[k][r])
				}
			}
			return nil
		}),
	)
	if err != nil {
		builder.Shutdown()
		return nil, err
	}
	return builder, nil
}
