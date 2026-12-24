package changes

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pipeline"
)

func TestNewDetectedRow(t *testing.T) {
	testCases := []struct {
		name               string
		signal             pipeline.Signal
		deployment         Deployment
		unixMilli          uint64
		evidence           Evidence
		expectedSignal     string
		expectedAttributes map[string]string
	}{
		{
			name:               "Traces_TraceAndSpanID",
			signal:             pipeline.SignalTraces,
			deployment:         Deployment{ServiceAttribute: "service.name", VersionAttribute: "service.version"},
			unixMilli:          1793865600000,
			evidence:           Evidence{TraceID: "5b8efff798038103d269b633813fc60c", SpanID: "eee19b7ec3c1b174"},
			expectedSignal:     "traces",
			expectedAttributes: map[string]string{"service_attribute": "service.name", "version_attribute": "service.version", "trace_id": "5b8efff798038103d269b633813fc60c", "span_id": "eee19b7ec3c1b174"},
		},
		{
			name:               "Logs_LogID",
			signal:             pipeline.SignalLogs,
			deployment:         Deployment{ServiceAttribute: "aws.ecs.task.family", VersionAttribute: "aws.ecs.task.revision"},
			unixMilli:          1793869200123,
			evidence:           Evidence{LogID: "2zEr1pXQm7cZ0bqK8eWJ4tYh3Ns"},
			expectedSignal:     "logs",
			expectedAttributes: map[string]string{"service_attribute": "aws.ecs.task.family", "version_attribute": "aws.ecs.task.revision", "log_id": "2zEr1pXQm7cZ0bqK8eWJ4tYh3Ns"},
		},
		{
			name:               "Metrics_MetricName",
			signal:             pipeline.SignalMetrics,
			deployment:         Deployment{ServiceAttribute: "server.address", VersionAttribute: "redis.version"},
			unixMilli:          1793872800999,
			evidence:           Evidence{MetricName: "redis.uptime"},
			expectedSignal:     "metrics",
			expectedAttributes: map[string]string{"service_attribute": "server.address", "version_attribute": "redis.version", "metric_name": "redis.uptime"},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			labels := Labels{Hash: testCase.unixMilli}

			row := NewDetectedRow(testCase.signal, labels, testCase.deployment, testCase.unixMilli, testCase.evidence)

			assert.Equal(t, Row{
				Kind:               "deployment",
				Signal:             testCase.expectedSignal,
				Labels:             labels,
				Source:             "detected",
				UnixMilli:          testCase.unixMilli,
				MetadataAttributes: testCase.expectedAttributes,
			}, row)
		})
	}
}

func TestNewPushedRow(t *testing.T) {
	testCases := []struct {
		name               string
		logID              string
		unixMilli          uint64
		recordAttributes   map[string]any
		expectedAttributes map[string]string
	}{
		{
			name:      "ConventionAttributes_KeptAsSent",
			logID:     "2zF0aB3cD4eF5gH6iJ7kL8mN9oP",
			unixMilli: 1793865600000,
			recordAttributes: map[string]any{
				"deployment.status": "succeeded", "deployment.id": "9182736455", "vcs.ref.head.revision": "9f1c2ab",
				"vcs.ref.head.name": "main", "vcs.repository.url.full": "https://github.com/acme/checkout",
				"cicd.pipeline.run.url.full": "https://github.com/acme/checkout/actions/runs/9182736455",
			},
			expectedAttributes: map[string]string{
				"log_id": "2zF0aB3cD4eF5gH6iJ7kL8mN9oP", "deployment.status": "succeeded", "deployment.id": "9182736455",
				"vcs.ref.head.revision": "9f1c2ab", "vcs.ref.head.name": "main", "vcs.repository.url.full": "https://github.com/acme/checkout",
				"cicd.pipeline.run.url.full": "https://github.com/acme/checkout/actions/runs/9182736455",
			},
		},
		{
			name:               "NoAttributes_OnlyLogID",
			logID:              "2zF1qR2sT3uV4wX5yZ6aB7cD8eF",
			unixMilli:          1793869200500,
			recordAttributes:   map[string]any{},
			expectedAttributes: map[string]string{"log_id": "2zF1qR2sT3uV4wX5yZ6aB7cD8eF"},
		},
		{
			name:               "OtherAttributes_Dropped",
			logID:              "2zF2gH3iJ4kL5mN6oP7qR8sT9uV",
			unixMilli:          1793872800001,
			recordAttributes:   map[string]any{"deployment.status": "failed", "replicas": int64(3), "ticket": "OPS-482", "signoz.__internal__.log_id": "2zF2gH3iJ4kL5mN6oP7qR8sT9uV"},
			expectedAttributes: map[string]string{"log_id": "2zF2gH3iJ4kL5mN6oP7qR8sT9uV", "deployment.status": "failed"},
		},
		{
			name:               "EmptyValue_KeyLeftOut",
			logID:              "2zF3wX4yZ5aB6cD7eF8gH9iJ0kL",
			unixMilli:          1793876400777,
			recordAttributes:   map[string]any{"deployment.status": "", "vcs.ref.head.name": "release/2026.12"},
			expectedAttributes: map[string]string{"log_id": "2zF3wX4yZ5aB6cD7eF8gH9iJ0kL", "vcs.ref.head.name": "release/2026.12"},
		},
		{
			name:               "NonStringValue_ConvertedToText",
			logID:              "2zF4mN5oP6qR7sT8uV9wX0yZ1aB",
			unixMilli:          1793880000250,
			recordAttributes:   map[string]any{"deployment.id": int64(31)},
			expectedAttributes: map[string]string{"log_id": "2zF4mN5oP6qR7sT8uV9wX0yZ1aB", "deployment.id": "31"},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			recordAttributes := pcommon.NewMap()
			require.NoError(t, recordAttributes.FromRaw(testCase.recordAttributes))
			labels := Labels{Hash: testCase.unixMilli}

			row := NewPushedRow(labels, "signoz.deployment", testCase.logID, testCase.unixMilli, recordAttributes)

			assert.Equal(t, Row{
				Kind:               "deployment",
				Signal:             "logs",
				Labels:             labels,
				Source:             "pushed",
				EventName:          "signoz.deployment",
				EventID:            testCase.logID,
				UnixMilli:          testCase.unixMilli,
				MetadataAttributes: testCase.expectedAttributes,
			}, row)
		})
	}
}
