package signozmeterconnector

import (
	"fmt"
	"time"

	"github.com/SigNoz/signoz-otel-collector/pkg/metering"
	"github.com/SigNoz/signoz-otel-collector/pkg/metricreductionrule"
)

// metric definitions for different telemetry signals
// naming based on the convention specified here - https://opentelemetry.io/docs/specs/semconv/general/naming/#metrics
const (
	metricNameSpansCount = "signoz.meter.span.count"
	metricDescSpansCount = "The number of spans observed."
	metricNameSpansSize  = "signoz.meter.span.size"
	metricDescSpansSize  = "The size of spans observed."

	// ingested counts every data point received. indexed (datapoint.count) is what is
	// stored and queryable: ingested minus the data points reduction rules condense.
	// SigNoz adds the condensed rows to datapoint.count separately.
	metricNameMetricsDataPointsCount         = "signoz.meter.metric.datapoint.count"
	metricDescMetricsDataPointsCount         = "The number of data points indexed."
	metricNameMetricsDataPointsIngestedCount = "signoz.meter.metric.datapoint.ingested.count"
	metricDescMetricsDataPointsIngestedCount = "The number of data points ingested."
	metricNameMetricsDataPointsSize          = "signoz.meter.metric.datapoint.size"
	metricDescMetricsDataPointsSize          = "The size of data points observed."

	metricNameLogsCount = "signoz.meter.log.count"
	metricDescLogsCount = "The number of log records observed."
	metricNameLogsSize  = "signoz.meter.log.size"
	metricDescLogsSize  = "The size of log records observed."
)

// Config for the connector
type Config struct {
	// the dimensions to record from telemetry data resource attributes for meter metrics labels
	Dimensions []Dimension `mapstructure:"dimensions"`

	// MetricsEmitInterval is the time period between when metrics are flushed or emitted to the configured MetricsExporter.
	MetricsFlushInterval time.Duration `mapstructure:"metrics_flush_interval"`

	// Rules names the signozmetricreductionrules extension whose rules decide which data
	// points are indexed.
	Rules *metricreductionrule.Config `mapstructure:"rules"`

	// prevent unkeyed literal initialization
	_ struct{}
}

// Dimension is a resource attribute the meters are split by.
type Dimension = metering.Dimension

func (c *Config) Validate() error {
	if err := metering.ValidateDimensions(c.Dimensions); err != nil {
		return fmt.Errorf("failed validating dimensions: %w", err)
	}

	return nil
}
