// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package signozsignaltometricsconnector

import (
	"cmp"
	"fmt"
	"slices"

	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/pmetric"

	"github.com/SigNoz/signoz-otel-collector/connectors/signozsignaltometricsconnector/config"
	"github.com/SigNoz/signoz-otel-collector/connectors/signozsignaltometricsconnector/program"
)

// compiledDefinition is a config.MetricDefinition with its programs compiled.
type compiledDefinition struct {
	identity  metricIdentity
	condition *program.Condition
	value     *program.Value
	// buckets is set for a histogram.
	buckets []float64
	// selectedAttributes are the attributes of a span or log record that
	// its data point carries, and selectedResourceAttributes those of its
	// resource that the produced resource carries. Both are sorted by key,
	// so definitions of one metric give the same attributes the same data
	// point.
	selectedAttributes         []config.Attribute
	selectedResourceAttributes []config.Attribute
}

// metricIdentity is what makes two metrics the same metric. Definitions with
// the same identity add to one metric.
type metricIdentity struct {
	name        string
	unit        string
	description string
	metricType  pmetric.MetricType
}

// compileDefinition compiles definition's programs against E.
func compileDefinition[E program.Env](definition config.MetricDefinition) (compiledDefinition, error) {
	compiled := compiledDefinition{
		identity: metricIdentity{
			name:        definition.Name,
			unit:        definition.Unit,
			description: definition.Description,
		},
		selectedAttributes:         sortAttributesByKey(definition.Attributes),
		selectedResourceAttributes: sortAttributesByKey(definition.IncludeResourceAttributes),
	}

	var err error
	compiled.condition, err = program.CompileCondition[E](definition.Condition)
	if err != nil {
		return compiled, fmt.Errorf("failed to compile condition: %w", err)
	}

	var valueProgramStr string
	switch {
	case definition.Histogram.HasValue():
		histogram := definition.Histogram.Get()
		compiled.identity.metricType = pmetric.MetricTypeHistogram
		compiled.buckets = histogram.Buckets
		if len(compiled.buckets) == 0 {
			compiled.buckets = config.DefaultHistogramBuckets
		}
		valueProgramStr = histogram.Value
	case definition.Sum.HasValue():
		compiled.identity.metricType = pmetric.MetricTypeSum
		valueProgramStr = definition.Sum.Get().Value
	}
	compiled.value, err = program.CompileValue[E](valueProgramStr)
	if err != nil {
		return compiled, fmt.Errorf("failed to compile value program: %w", err)
	}

	return compiled, nil
}

func sortAttributesByKey(selection []config.Attribute) []config.Attribute {
	sorted := slices.Clone(selection)
	slices.SortFunc(sorted, func(a, b config.Attribute) int {
		return cmp.Compare(a.Key, b.Key)
	})
	return sorted
}

// isSatisfiedBy reports whether spanOrLogAttributes has every attribute the
// definition requires: each selected one that is not optional.
func (definition *compiledDefinition) isSatisfiedBy(spanOrLogAttributes pcommon.Map) bool {
	for _, selected := range definition.selectedAttributes {
		if selected.Optional {
			continue
		}
		if _, ok := spanOrLogAttributes.Get(selected.Key); !ok {
			return false
		}
	}
	return true
}

// copySelectedAttributes copies the selected attributes that
// spanOrLogAttributes has to dataPointAttributes.
func (definition *compiledDefinition) copySelectedAttributes(dataPointAttributes, spanOrLogAttributes pcommon.Map) {
	copyAttributesOfSelection(dataPointAttributes, definition.selectedAttributes, spanOrLogAttributes)
}

// copySelectedResourceAttributes copies the selected resource attributes that
// spanOrLogResourceAttributes has to producedResourceAttributes.
func (definition *compiledDefinition) copySelectedResourceAttributes(producedResourceAttributes, spanOrLogResourceAttributes pcommon.Map) {
	copyAttributesOfSelection(producedResourceAttributes, definition.selectedResourceAttributes, spanOrLogResourceAttributes)
}

// copyAttributesOfSelection copies the attributes of selection that
// sourceAttributes has to destinationAttributes.
func copyAttributesOfSelection(destinationAttributes pcommon.Map, selection []config.Attribute, sourceAttributes pcommon.Map) {
	for _, selected := range selection {
		if value, ok := sourceAttributes.Get(selected.Key); ok {
			value.CopyTo(destinationAttributes.PutEmpty(selected.Key))
		}
	}
}
