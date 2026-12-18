// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package config

import (
	"errors"
	"fmt"

	"go.opentelemetry.io/collector/config/configoptional"

	"github.com/SigNoz/signoz-otel-collector/connectors/signozsignaltometricsconnector/program"
)

// Config for the connector. Each configuration field describes the metrics
// to produce from a specific signal. Either list may be empty.
type Config struct {
	SpanToMetricDefinitions []MetricDefinition `mapstructure:"spans"`
	LogToMetricDefinitions  []MetricDefinition `mapstructure:"logs"`
}

// MetricDefinition defines one metric the connector produces. Its condition
// and the value of its metric are expr programs: over program.Span under
// spans, and over program.Log under logs.
type MetricDefinition struct {
	Name        string `mapstructure:"name"`
	Description string `mapstructure:"description"`
	// Unit, if not-empty, will set the unit associated with the metric.
	// See: https://github.com/open-telemetry/opentelemetry-collector/blob/b06236cc794982916cc956f20828b3e18eb33264/pdata/pmetric/generated_metric.go#L72-L81
	Unit string `mapstructure:"unit"`
	// IncludeResourceAttributes are the resource attributes the metric
	// carries. An empty list carries none.
	IncludeResourceAttributes []Attribute `mapstructure:"include_resource_attributes"`
	Attributes                []Attribute `mapstructure:"attributes"`
	// Condition, when not empty, has to be true for data to be processed
	// into the metric.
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
	// Buckets must be strictly increasing. Left empty, they are
	// DefaultHistogramBuckets.
	Buckets []float64 `mapstructure:"buckets"`
	Value   string    `mapstructure:"value"`
}

// DefaultHistogramBuckets are the bounds of a histogram that sets none.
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
		if err := validateMetricDefinition[program.Span](definition); err != nil {
			errs = errors.Join(errs, fmt.Errorf("failed to validate spans[%d] %q: %w", i, definition.Name, err))
		}
	}
	for i := range c.LogToMetricDefinitions {
		definition := &c.LogToMetricDefinitions[i]
		if err := validateMetricDefinition[program.Log](definition); err != nil {
			errs = errors.Join(errs, fmt.Errorf("failed to validate logs[%d] %q: %w", i, definition.Name, err))
		}
	}
	return errs
}

// validateMetricDefinition compiles definition's programs against E:
// program.Span for a definition under spans, program.Log for one under logs.
func validateMetricDefinition[E program.Env](definition *MetricDefinition) error {
	if definition.Name == "" {
		return errors.New("missing required metric name configuration")
	}
	if err := validateAttributes(definition.IncludeResourceAttributes); err != nil {
		return fmt.Errorf("include_resource_attributes validation failed: %w", err)
	}
	if err := validateAttributes(definition.Attributes); err != nil {
		return fmt.Errorf("attributes validation failed: %w", err)
	}
	if _, err := program.CompileCondition[E](definition.Condition); err != nil {
		return fmt.Errorf("failed to compile condition: %w", err)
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
	for i := 1; i < len(buckets); i++ {
		if buckets[i] <= buckets[i-1] {
			return fmt.Errorf("buckets must be strictly increasing, found %v after %v", buckets[i], buckets[i-1])
		}
	}
	return nil
}

func validateValueProgram[E program.Env](programStr string) error {
	if programStr == "" {
		return errors.New("value program is required")
	}
	if _, err := program.CompileValue[E](programStr); err != nil {
		return fmt.Errorf("failed to compile value program: %w", err)
	}
	return nil
}
