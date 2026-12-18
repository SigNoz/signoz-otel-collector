// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package config

import (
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
				`failed to validate spans[0] "": missing required metric name`,
				`failed to validate logs[0] "": missing required metric name`,
			},
		},
		{
			name:  "AttributeWithoutKey",
			entry: "no_key_attributes",
			errorMsgs: []string{
				`failed to validate spans[0] "signoz.derived.span.sum": attributes validation failed: attribute key missing`,
				`failed to validate logs[0] "signoz.derived.log.sum": attributes validation failed: attribute key missing`,
			},
		},
		{
			name:  "DuplicateAttributes",
			entry: "duplicate_attributes",
			errorMsgs: []string{
				`failed to validate spans[0] "signoz.derived.span.sum": attributes validation failed: duplicate key found in attributes config: key.1`,
				`failed to validate logs[0] "signoz.derived.log.sum": attributes validation failed: duplicate key found in attributes config: key.1`,
			},
		},
		{
			name:  "HistogramWithoutValue",
			entry: "invalid_histogram",
			errorMsgs: []string{
				`failed to validate spans[0] "signoz.derived.span.histogram": histogram validation failed: value program is required`,
				`failed to validate logs[0] "signoz.derived.log.histogram": histogram validation failed: value program is required`,
			},
		},
		{
			name:  "HistogramBuckets_NaNOrInfinity",
			entry: "non_finite_buckets",
			errorMsgs: []string{
				`failed to validate spans[0] "signoz.derived.span.histogram": histogram validation failed: buckets must be numbers, found NaN`,
				`failed to validate logs[0] "signoz.derived.log.histogram": histogram validation failed: buckets must not include +Inf: values above the last bucket are already counted in a bucket of their own`,
			},
		},
		{
			name:  "HistogramBuckets_NotStrictlyIncreasing",
			entry: "non_increasing_buckets",
			errorMsgs: []string{
				`failed to validate spans[0] "signoz.derived.span.histogram": histogram validation failed: buckets must be strictly increasing, found 50 after 100`,
				`failed to validate logs[0] "signoz.derived.log.histogram": histogram validation failed: buckets must be strictly increasing, found 5 after 5`,
			},
		},
		{
			name:  "SumWithoutValue",
			entry: "invalid_sum",
			errorMsgs: []string{
				`failed to validate spans[0] "signoz.derived.span.sum": sum validation failed: value program is required`,
				`failed to validate logs[0] "signoz.derived.log.sum": sum validation failed: value program is required`,
			},
		},
		{
			name:  "MultipleMetrics",
			entry: "multiple_metric",
			errorMsgs: []string{
				`failed to validate spans[0] "signoz.derived.span.sum": exactly one of the metrics must be defined, 2 found`,
				`failed to validate logs[0] "signoz.derived.log.sum": exactly one of the metrics must be defined, 2 found`,
			},
		},
		{
			name:  "ValueProgram_UnknownFunction",
			entry: "invalid_value_program",
			errorMsgs: []string{
				`failed to validate spans[0] "signoz.derived.span.sum": sum validation failed: failed to compile value program`,
				`failed to validate logs[0] "signoz.derived.log.sum": sum validation failed: failed to compile value program`,
			},
		},
		{
			name:  "Condition_UnknownName",
			entry: "invalid_condition",
			errorMsgs: []string{
				`failed to validate spans[0] "signoz.derived.span.sum": failed to compile condition`,
				`failed to validate logs[0] "signoz.derived.log.sum": failed to compile condition`,
			},
		},
		{
			name:  "FieldOfOtherSignal",
			entry: "other_signal_fields",
			errorMsgs: []string{
				`failed to validate spans[0] "signoz.derived.span.sum": failed to compile condition`,
				`failed to validate logs[0] "signoz.derived.log.sum": sum validation failed: failed to compile value program`,
			},
		},
		{
			name:  "Full_Valid",
			entry: "valid_full",
			expected: &Config{
				SpanToMetricDefinitions: []MetricDefinition{
					{
						Name:                      "signoz.derived.span.histogram",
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
						Name:        "signoz.derived.span.count",
						Description: "Count",
						Sum:         configoptional.Some(Sum{Value: "1"}),
					},
				},
				LogToMetricDefinitions: []MetricDefinition{
					{
						Name:                      "signoz.derived.log.sum",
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
						Name:        "signoz.derived.log.histogram",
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

func TestValidateMetricName(t *testing.T) {
	testCases := []struct {
		name          string
		metricName    string
		expectedError string
	}{
		{name: "PrefixAndSegments_Valid", metricName: "signoz.derived.checkout.request.count"},
		{name: "UnderscoresAndDigits_Valid", metricName: "signoz.derived.http2_requests.p99"},
		{name: "Empty", metricName: "", expectedError: "missing required metric name configuration"},
		{name: "NoPrefix", metricName: "checkout.request.count", expectedError: "must start with"},
		{name: "PrefixWithoutDot", metricName: "signoz.derived", expectedError: "must start with"},
		{name: "LongerFirstSegments", metricName: "signoz.derivedx.count", expectedError: "must start with"},
		{name: "UnderscoreForPrefixDot", metricName: "signoz.derived_count", expectedError: "must start with"},
		{name: "UppercasePrefix", metricName: "SIGNOZ.DERIVED.count", expectedError: "must start with"},
		{name: "NothingAfterPrefix", metricName: "signoz.derived.", expectedError: "must be lowercase letters and digits"},
		{name: "Uppercase", metricName: "signoz.derived.Checkout.Count", expectedError: "must be lowercase letters and digits"},
		{name: "Space", metricName: "signoz.derived.checkout count", expectedError: "must be lowercase letters and digits"},
		{name: "Hyphen", metricName: "signoz.derived.checkout-count", expectedError: "must be lowercase letters and digits"},
		{name: "NonASCIILetter", metricName: "signoz.derived.café", expectedError: "must be lowercase letters and digits"},
		{name: "EmptySegment", metricName: "signoz.derived.orders..count", expectedError: "must be lowercase letters and digits"},
		{name: "TrailingDot", metricName: "signoz.derived.orders.", expectedError: "must be lowercase letters and digits"},
		{name: "LeadingUnderscore", metricName: "signoz.derived._orders", expectedError: "must be lowercase letters and digits"},
		{name: "LeadingDigit", metricName: "signoz.derived.9lives", expectedError: "must be lowercase letters and digits"},
		{name: "TrailingNewline", metricName: "signoz.derived.orders\n", expectedError: "must be lowercase letters and digits"},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			err := ValidateMetricName(testCase.metricName)

			if testCase.expectedError == "" {
				assert.NoError(t, err)
				return
			}
			assert.ErrorContains(t, err, testCase.expectedError)
		})
	}
}
