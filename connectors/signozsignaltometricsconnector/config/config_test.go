// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package config

import (
	"fmt"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/config/configoptional"
	"go.opentelemetry.io/collector/confmap"
	"go.opentelemetry.io/collector/confmap/confmaptest"

	"github.com/SigNoz/signoz-otel-collector/connectors/signozsignaltometricsconnector/internal/metadata"
)

func TestConfig(t *testing.T) {
	testCases := []struct {
		name      string
		entry     string // name of the entry in testdata/config.yaml
		expected  *Config
		errorMsgs []string // all error message are checked
	}{
		{
			name:     "EmptyLists_Valid",
			entry:    "empty",
			expected: &Config{SpanToMetricDefinitions: []MetricDefinition{}, LogToMetricDefinitions: []MetricDefinition{}},
		},
		{
			name:  "WithoutName",
			entry: "without_name",
			errorMsgs: []string{
				formatValidationError(t, "spans", "missing required metric name"),
				formatValidationError(t, "logs", "missing required metric name"),
			},
		},
		{
			name:  "AttributeWithoutKey",
			entry: "no_key_attributes",
			errorMsgs: []string{
				formatValidationError(t, "spans", "attributes validation failed: attribute key missing"),
				formatValidationError(t, "logs", "attributes validation failed: attribute key missing"),
			},
		},
		{
			name:  "DuplicateAttributes",
			entry: "duplicate_attributes",
			errorMsgs: []string{
				formatValidationError(t, "spans", "attributes validation failed: duplicate key found in attributes config: key.1"),
				formatValidationError(t, "logs", "attributes validation failed: duplicate key found in attributes config: key.1"),
			},
		},
		{
			name:  "HistogramWithoutValue",
			entry: "invalid_histogram",
			errorMsgs: []string{
				formatValidationError(t, "spans", "histogram validation failed: value program is required"),
				formatValidationError(t, "logs", "histogram validation failed: value program is required"),
			},
		},
		{
			name:  "SumWithoutValue",
			entry: "invalid_sum",
			errorMsgs: []string{
				formatValidationError(t, "spans", "sum validation failed: value program is required"),
				formatValidationError(t, "logs", "sum validation failed: value program is required"),
			},
		},
		{
			name:  "MultipleMetrics",
			entry: "multiple_metric",
			errorMsgs: []string{
				formatValidationError(t, "spans", "exactly one of the metrics must be defined, 2 found"),
				formatValidationError(t, "logs", "exactly one of the metrics must be defined, 2 found"),
			},
		},
		{
			name:  "ValueProgram_UnknownFunction",
			entry: "invalid_value_program",
			errorMsgs: []string{
				formatValidationError(t, "spans", "sum validation failed: failed to compile value program"),
				formatValidationError(t, "logs", "sum validation failed: failed to compile value program"),
			},
		},
		{
			name:  "Condition_UnknownName",
			entry: "invalid_condition",
			errorMsgs: []string{
				formatValidationError(t, "spans", "failed to compile condition"),
				formatValidationError(t, "logs", "failed to compile condition"),
			},
		},
		{
			name:  "FieldOfOtherSignal",
			entry: "other_signal_fields",
			errorMsgs: []string{
				formatValidationError(t, "spans", "failed to compile condition"),
				formatValidationError(t, "logs", "sum validation failed: failed to compile value program"),
			},
		},
		{
			name:  "Full_Valid",
			entry: "valid_full",
			expected: &Config{
				SpanToMetricDefinitions: []MetricDefinition{
					{
						Name:                      "span.histogram",
						Description:               "Histogram",
						Unit:                      "us",
						IncludeResourceAttributes: []Attribute{{Key: "key.1"}},
						Attributes: []Attribute{
							{Key: "key.2"},
							{Key: "key.3", Optional: true},
						},
						Condition: `(resource['service.name'] == 'checkout' and kind_string == 'Server' and http_method in ['GET', 'POST']) or attributes['some.optional.1'] != nil`,
						Histogram: configoptional.Some(Histogram{
							Buckets: []float64{1.1, 11.1, 111.1},
							Value:   "duration_nano / 1000",
						}),
					},
					{
						Name:        "span.count",
						Description: "Count",
						Sum:         configoptional.Some(Sum{Value: "1"}),
					},
				},
				LogToMetricDefinitions: []MetricDefinition{
					{
						Name:                      "log.sum",
						Description:               "Sum",
						Unit:                      "1",
						IncludeResourceAttributes: []Attribute{{Key: "key.1"}},
						Attributes: []Attribute{
							{Key: "key.2"},
							{Key: "key.3", Optional: true},
						},
						Condition: `severity_text == 'ERROR' and body contains 'payment failed' and not (attributes['reason'] matches '^retry')`,
						Sum:       configoptional.Some(Sum{Value: "float(attributes['amount'])"}),
					},
					{
						Name:        "log.histogram",
						Description: "Histogram without buckets",
						Histogram:   configoptional.Some(Histogram{Value: "severity_number"}),
					},
				},
			},
		},
	}

	cm, err := confmaptest.LoadConf(filepath.Join("..", "testdata", "config.yaml"))
	require.NoError(t, err)

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			cfg := &Config{}
			sub, err := cm.Sub(component.NewIDWithName(metadata.Type, testCase.entry).String())
			require.NoError(t, err)
			require.NoError(t, sub.Unmarshal(&cfg))

			err = confmap.Validate(cfg)
			if len(testCase.errorMsgs) > 0 {
				for _, errMsg := range testCase.errorMsgs {
					assert.ErrorContains(t, err, errMsg)
				}
				return
			}

			assert.NoError(t, err)
			assert.Equal(t, testCase.expected, cfg)
		})
	}
}

func formatValidationError(t *testing.T, signal, errMsg string) string {
	t.Helper()

	switch signal {
	case "spans", "logs":
		return fmt.Sprintf("failed to validate %s configuration: %s", signal, errMsg)
	default:
		panic("unhandled signal type")
	}
}
