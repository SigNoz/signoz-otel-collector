// Package spanmetrics names the metrics the signozspanmetrics processor
// generates from spans, as the signozclickhousemetrics exporter stores them.
// Keep in sync with spanMetrics in SigNoz's pkg/querybuilder/metric_spellings.go.
package spanmetrics

var spanMetrics = map[string]struct{}{
	"signoz_calls_total":                 {},
	"signoz_latency":                     {},
	"signoz_latency.bucket":              {},
	"signoz_latency.sum":                 {},
	"signoz_latency.count":               {},
	"signoz_latency.min":                 {},
	"signoz_latency.max":                 {},
	"signoz_db_latency_sum":              {},
	"signoz_db_latency_count":            {},
	"signoz_external_call_latency_sum":   {},
	"signoz_external_call_latency_count": {},
}

// IsSpanMetric reports whether the span-metrics processor writes metricName.
func IsSpanMetric(metricName string) bool {
	_, ok := spanMetrics[metricName]
	return ok
}
