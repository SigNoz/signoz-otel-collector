package changes

import (
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pipeline"
)

const (
	KindDeployment = "deployment"

	SourceDetected = "detected"
	SourcePushed   = "pushed"

	EventNameSignozDeployment = "signoz.deployment"

	metadataServiceAttribute = "service_attribute"
	metadataVersionAttribute = "version_attribute"
	metadataTraceID          = "trace_id"
	metadataSpanID           = "span_id"
	metadataLogID            = "log_id"
	metadataMetricName       = "metric_name"
)

// pushedMetadataKeys are the only log record attributes a pushed row keeps.
var pushedMetadataKeys = []string{
	"deployment.status",
	"deployment.id",
	"vcs.ref.head.revision",
	"vcs.ref.head.name",
	"vcs.repository.url.full",
	"cicd.pipeline.run.url.full",
}

// Row is one row of signoz_metadata.changes. UnixMilli is its first reported, last reported and metadata time.
type Row struct {
	Kind               string
	Signal             string
	Labels             Labels
	Source             string
	EventName          string
	EventID            string
	UnixMilli          uint64
	MetadataAttributes map[string]string
}

// Evidence points to the span, log or metric that showed the version.
type Evidence struct {
	TraceID    string
	SpanID     string
	LogID      string
	MetricName string
}

func NewDetectedRow(signal pipeline.Signal, labels Labels, deployment Deployment, unixMilli uint64, evidence Evidence) Row {
	attributes := map[string]string{
		metadataServiceAttribute: deployment.ServiceAttribute,
		metadataVersionAttribute: deployment.VersionAttribute,
	}
	for key, value := range map[string]string{
		metadataTraceID:    evidence.TraceID,
		metadataSpanID:     evidence.SpanID,
		metadataLogID:      evidence.LogID,
		metadataMetricName: evidence.MetricName,
	} {
		if value != "" {
			attributes[key] = value
		}
	}
	return Row{
		Kind:               KindDeployment,
		Signal:             signal.String(),
		Labels:             labels,
		Source:             SourceDetected,
		UnixMilli:          unixMilli,
		MetadataAttributes: attributes,
	}
}

func NewPushedRow(labels Labels, eventName string, logID string, unixMilli uint64, recordAttributes pcommon.Map) Row {
	attributes := make(map[string]string, len(pushedMetadataKeys)+1)
	for _, key := range pushedMetadataKeys {
		if value := readString(recordAttributes, key); value != "" {
			attributes[key] = value
		}
	}
	attributes[metadataLogID] = logID
	return Row{
		Kind:               KindDeployment,
		Signal:             pipeline.SignalLogs.String(),
		Labels:             labels,
		Source:             SourcePushed,
		EventName:          eventName,
		EventID:            logID,
		UnixMilli:          unixMilli,
		MetadataAttributes: attributes,
	}
}
