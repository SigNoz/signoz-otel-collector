// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package config

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"

	"github.com/SigNoz/baseplate.go/expr"
	"go.opentelemetry.io/collector/config/configoptional"

	"github.com/SigNoz/signoz-otel-collector/connectors/signozsignaltometricsconnector/programenv"
)

const MetricNamePrefix = "signoz.derived."

// metricNameAfterPrefixRule is the name rule of the SigNoz semantic
// conventions.
var metricNameAfterPrefixRule = regexp.MustCompile(`^[a-z][a-z0-9]*([._][a-z0-9]+)*$`)

// Config may leave either list empty.
type Config struct {
	SpanToMetricDefinitions []MetricDefinition `mapstructure:"spans"`
	LogToMetricDefinitions  []MetricDefinition `mapstructure:"logs"`
}

// MetricDefinition has expr programs as its condition and its value: over
// programenv.Span under spans, and over programenv.Log under logs.
type MetricDefinition struct {
	Name        string `mapstructure:"name"`
	Description string `mapstructure:"description"`
	// Unit, if not-empty, will set the unit associated with the metric.
	// See: https://github.com/open-telemetry/opentelemetry-collector/blob/b06236cc794982916cc956f20828b3e18eb33264/pdata/pmetric/generated_metric.go#L72-L81
	Unit string `mapstructure:"unit"`
	// IncludeResourceAttributes left empty carries none.
	IncludeResourceAttributes []Attribute `mapstructure:"include_resource_attributes"`
	Attributes                []Attribute `mapstructure:"attributes"`
	// Condition left empty matches every span or log record.
	Condition string                             `mapstructure:"condition"`
	Histogram configoptional.Optional[Histogram] `mapstructure:"histogram"`
	Sum       configoptional.Optional[Sum]       `mapstructure:"sum"`
}

type Attribute struct {
	Key string `mapstructure:"key"`
	// Optional keeps a span or log record that lacks the attribute in the
	// metric, on a data point without it. Otherwise it is left out.
	Optional bool `mapstructure:"optional"`
}

type Histogram struct {
	// Buckets must be finite and strictly increasing. Left empty, they are
	// DefaultHistogramBuckets.
	Buckets []float64 `mapstructure:"buckets"`
	Value   string    `mapstructure:"value"`
}

var DefaultHistogramBuckets = []float64{
	2, 4, 6, 8, 10, 50, 100, 200, 400, 800, 1000, 1400, 2000, 5000, 10_000, 15_000,
}

type Sum struct {
	Value string `mapstructure:"value"`
}

// Validate reports every invalid definition, not only the first.
func (c *Config) Validate() error {
	var errs error
	for i := range c.SpanToMetricDefinitions {
		definition := &c.SpanToMetricDefinitions[i]
		if err := validateMetricDefinition[programenv.Span](definition); err != nil {
			errs = errors.Join(errs, fmt.Errorf("failed to validate spans[%d] %q: %w", i, definition.Name, err))
		}
	}
	for i := range c.LogToMetricDefinitions {
		definition := &c.LogToMetricDefinitions[i]
		if err := validateMetricDefinition[programenv.Log](definition); err != nil {
			errs = errors.Join(errs, fmt.Errorf("failed to validate logs[%d] %q: %w", i, definition.Name, err))
		}
	}
	return errs
}

func validateMetricDefinition[E programenv.Env](definition *MetricDefinition) error {
	if err := ValidateMetricName(definition.Name); err != nil {
		return err
	}
	if err := validateAttributes(definition.IncludeResourceAttributes); err != nil {
		return fmt.Errorf("include_resource_attributes validation failed: %w", err)
	}
	if err := validateAttributes(definition.Attributes); err != nil {
		return fmt.Errorf("attributes validation failed: %w", err)
	}
	if definition.Condition != "" {
		if _, err := expr.Compile(definition.Condition, expr.TypedStatic(*new(E))); err != nil {
			return fmt.Errorf("failed to compile condition: %w", err)
		}
	}

	var metricsDefinedCount int
	if definition.Histogram.HasValue() {
		metricsDefinedCount++
		if err := validateValueProgram[E](definition.Histogram.Get().Value); err != nil {
			return fmt.Errorf("histogram validation failed: %w", err)
		}
		if err := validateBuckets(definition.Histogram.Get().Buckets); err != nil {
			return fmt.Errorf("histogram validation failed: %w", err)
		}
	}
	if definition.Sum.HasValue() {
		metricsDefinedCount++
		if err := validateValueProgram[E](definition.Sum.Get().Value); err != nil {
			return fmt.Errorf("sum validation failed: %w", err)
		}
	}
	if metricsDefinedCount != 1 {
		return fmt.Errorf("exactly one of the metrics must be defined, %d found", metricsDefinedCount)
	}
	return nil
}

// ValidateMetricName does not check that the name is free: only the app
// knows which metrics exist.
func ValidateMetricName(name string) error {
	if name == "" {
		return errors.New("missing required metric name configuration")
	}
	afterPrefix, hasPrefix := strings.CutPrefix(name, MetricNamePrefix)
	if !hasPrefix {
		return fmt.Errorf("metric name must start with %q", MetricNamePrefix)
	}
	if !metricNameAfterPrefixRule.MatchString(afterPrefix) {
		return fmt.Errorf("metric name after %q must be lowercase letters and digits in segments separated by '.' or '_', starting with a letter", MetricNamePrefix)
	}
	return nil
}

func validateAttributes(attrs []Attribute) error {
	seenKeys := map[string]struct{}{}
	for _, attr := range attrs {
		if attr.Key == "" {
			return errors.New("attribute key missing")
		}
		if _, ok := seenKeys[attr.Key]; ok {
			return fmt.Errorf("duplicate key found in attributes config: %s", attr.Key)
		}
		seenKeys[attr.Key] = struct{}{}
	}
	return nil
}

func validateBuckets(buckets []float64) error {
	for i, bucket := range buckets {
		if math.IsNaN(bucket) {
			return errors.New("buckets must be numbers, found NaN")
		}
		if math.IsInf(bucket, 0) {
			return fmt.Errorf("buckets must not include %v: values above the last bucket are already counted in a bucket of their own", bucket)
		}
		if i > 0 && bucket <= buckets[i-1] {
			return fmt.Errorf("buckets must be strictly increasing, found %v after %v", bucket, buckets[i-1])
		}
	}
	return nil
}

func validateValueProgram[E programenv.Env](programStr string) error {
	if programStr == "" {
		return errors.New("value program is required")
	}
	if _, err := expr.CompileValue(programStr, expr.TypedStatic(*new(E))); err != nil {
		return fmt.Errorf("failed to compile value program: %w", err)
	}
	return nil
}
