//go:generate mdatagen metadata.yaml

// Package signoztemplateminerprocessor puts each log body into a Drain3 pattern.
// Collectors share the patterns through ClickHouse and agree on them by
// replaying the same records in the same order.
package signoztemplateminerprocessor // import "github.com/SigNoz/signoz-otel-collector/processor/signoztemplateminerprocessor"
