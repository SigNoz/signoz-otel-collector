//go:generate mdatagen metadata.yaml

// Package signoztemplateminerexporter puts each log body into a Drain3 pattern
// and writes (log_id, pattern_id) rows to ClickHouse. Collectors agree on the
// patterns by replaying the same records in the same order.
package signoztemplateminerexporter // import "github.com/SigNoz/signoz-otel-collector/exporter/signoztemplateminerexporter"
