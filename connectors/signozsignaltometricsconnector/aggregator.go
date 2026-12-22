package signozsignaltometricsconnector

import (
	"encoding/binary"
	"math"
	"sort"
	"strconv"
	"time"

	"fmt"
	"reflect"

	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/otel/attribute"
	"go.uber.org/zap"

	"github.com/SigNoz/signoz-otel-collector/connectors/signozsignaltometricsconnector/config"
	"github.com/SigNoz/signoz-otel-collector/connectors/signozsignaltometricsconnector/internal/metadata"
)

// aggregator turns the spans or log records of one Consume call into the
// delta metrics of its definitions.
type aggregator struct {
	definitions          []compiledDefinition
	collectorIDAttribute attribute.KeyValue
	logger               *zap.Logger

	metrics                               pmetric.Metrics
	timestamp                             pcommon.Timestamp
	resourceFingerprintToProducedResource map[string]*producedResource

	fingerprintBuffer []byte

	definitionToSkippedSpansOrLogs map[*compiledDefinition]*skippedSpansOrLogs
}

type producedResource struct {
	metricSlice              pmetric.MetricSlice
	identityToProducedMetric map[metricIdentity]*producedMetric
}

type producedMetric struct {
	pmetric.Metric
	pointFingerprintToDataPointIndex map[string]int
}

type skippedSpansOrLogs struct {
	count      int
	firstError error
}

func newAggregator(definitions []compiledDefinition, collectorIDAttribute attribute.KeyValue, logger *zap.Logger) *aggregator {
	return &aggregator{
		definitions:                           definitions,
		collectorIDAttribute:                  collectorIDAttribute,
		logger:                                logger,
		metrics:                               pmetric.NewMetrics(),
		timestamp:                             pcommon.NewTimestampFromTime(time.Now()),
		resourceFingerprintToProducedResource: map[string]*producedResource{},
		definitionToSkippedSpansOrLogs:        map[*compiledDefinition]*skippedSpansOrLogs{},
	}
}

// aggregateOneIntoMetrics takes env as a programenv.Span or a programenv.Log.
func (a *aggregator) aggregateOneIntoMetrics(env any, spanOrLogAttributes, spanOrLogResourceAttributes pcommon.Map) {
	for i := range a.definitions {
		definition := &a.definitions[i]
		if !definition.isSatisfiedBy(spanOrLogAttributes) {
			continue
		}

		if definition.condition != nil {
			matched, err := definition.condition.Bool(env)
			if err != nil {
				a.countSkippedSpanOrLog(definition, err)
				continue
			}
			if !matched {
				continue
			}
		}

		result, err := definition.value.Run(env)
		if err != nil {
			a.countSkippedSpanOrLog(definition, err)
			continue
		}
		value, err := convertToNumber(result)
		if err != nil {
			a.countSkippedSpanOrLog(definition, err)
			continue
		}

		a.addValueToMetricDataPoint(definition, spanOrLogAttributes, spanOrLogResourceAttributes, value)
	}
}

func (a *aggregator) countSkippedSpanOrLog(definition *compiledDefinition, programError error) {
	skipped, ok := a.definitionToSkippedSpansOrLogs[definition]
	if !ok {
		skipped = &skippedSpansOrLogs{firstError: programError}
		a.definitionToSkippedSpansOrLogs[definition] = skipped
	}
	skipped.count++
}

func (a *aggregator) logSkippedSpansOrLogs() {
	for definition, skipped := range a.definitionToSkippedSpansOrLogs {
		a.logger.Warn(
			"program failed, skipped spans or log records",
			zap.String("name", definition.identity.name),
			zap.Int("skipped", skipped.count),
			zap.NamedError("first_error", skipped.firstError),
		)
	}
}

func (a *aggregator) addValueToMetricDataPoint(definition *compiledDefinition, spanOrLogAttributes, spanOrLogResourceAttributes pcommon.Map, value any) {
	resource := a.findOrCreateProducedResource(definition, spanOrLogResourceAttributes)
	metric := resource.findOrCreateMetric(definition)

	pointFingerprint := a.buildFingerprint(definition.selectedAttributes, spanOrLogAttributes)
	index, exists := metric.pointFingerprintToDataPointIndex[string(pointFingerprint)]
	if !exists {
		index = len(metric.pointFingerprintToDataPointIndex)
		metric.pointFingerprintToDataPointIndex[string(pointFingerprint)] = index
	}

	switch definition.identity.metricType {
	case pmetric.MetricTypeSum:
		points := metric.Sum().DataPoints()
		if !exists {
			point := points.AppendEmpty()
			point.SetTimestamp(a.timestamp)
			a.fillMetricDataPointAttributes(point.Attributes(), definition, spanOrLogAttributes)
		}
		addValueToSumMetricDataPoint(points.At(index), value)
	case pmetric.MetricTypeHistogram:
		points := metric.Histogram().DataPoints()
		if !exists {
			point := points.AppendEmpty()
			point.SetTimestamp(a.timestamp)
			a.fillMetricDataPointAttributes(point.Attributes(), definition, spanOrLogAttributes)
			point.ExplicitBounds().FromRaw(definition.buckets)
			point.BucketCounts().FromRaw(make([]uint64, len(definition.buckets)+1))
		}
		addValueToHistogramMetricDataPoint(points.At(index), value)
	}
}

func (a *aggregator) findOrCreateProducedResource(definition *compiledDefinition, spanOrLogResourceAttributes pcommon.Map) *producedResource {
	resourceFingerprint := a.buildFingerprint(definition.selectedResourceAttributes, spanOrLogResourceAttributes)
	if resource, ok := a.resourceFingerprintToProducedResource[string(resourceFingerprint)]; ok {
		return resource
	}

	resourceMetrics := a.metrics.ResourceMetrics().AppendEmpty()
	definition.copySelectedResourceAttributes(resourceMetrics.Resource().Attributes(), spanOrLogResourceAttributes)
	scopeMetrics := resourceMetrics.ScopeMetrics().AppendEmpty()
	scopeMetrics.Scope().SetName(metadata.ScopeName)
	resource := &producedResource{metricSlice: scopeMetrics.Metrics(), identityToProducedMetric: map[metricIdentity]*producedMetric{}}
	a.resourceFingerprintToProducedResource[string(resourceFingerprint)] = resource

	return resource
}

func (r *producedResource) findOrCreateMetric(definition *compiledDefinition) *producedMetric {
	if metric, ok := r.identityToProducedMetric[definition.identity]; ok {
		return metric
	}

	metric := &producedMetric{Metric: r.metricSlice.AppendEmpty(), pointFingerprintToDataPointIndex: map[string]int{}}
	metric.SetName(definition.identity.name)
	metric.SetUnit(definition.identity.unit)
	metric.SetDescription(definition.identity.description)
	switch definition.identity.metricType {
	case pmetric.MetricTypeSum:
		sum := metric.SetEmptySum()
		sum.SetAggregationTemporality(pmetric.AggregationTemporalityDelta)
		sum.SetIsMonotonic(true)
	case pmetric.MetricTypeHistogram:
		metric.SetEmptyHistogram().SetAggregationTemporality(pmetric.AggregationTemporalityDelta)
	}
	r.identityToProducedMetric[definition.identity] = metric

	return metric
}

// buildFingerprint returns a slice the next call overwrites.
func (a *aggregator) buildFingerprint(selection []config.Attribute, sourceAttributes pcommon.Map) []byte {
	a.fingerprintBuffer = appendAttributesFingerprint(a.fingerprintBuffer[:0], selection, sourceAttributes)
	return a.fingerprintBuffer
}

func (a *aggregator) fillMetricDataPointAttributes(dataPointAttributes pcommon.Map, definition *compiledDefinition, spanOrLogAttributes pcommon.Map) {
	dataPointAttributes.EnsureCapacity(len(definition.selectedAttributes) + 1)
	definition.copySelectedAttributes(dataPointAttributes, spanOrLogAttributes)
	dataPointAttributes.PutStr(string(a.collectorIDAttribute.Key), a.collectorIDAttribute.Value.AsString())
}

// convertToNumber returns an integer result as int64 and a float result as
// float64, whatever width the program gave it. An integer above the int64
// range comes back as a float64. NaN, an infinity and any result that is not
// a number are errors.
func convertToNumber(result any) (any, error) {
	number := reflect.ValueOf(result)
	switch {
	case number.CanInt():
		return number.Int(), nil
	case number.CanUint():
		if number.Uint() > math.MaxInt64 {
			return float64(number.Uint()), nil
		}
		return int64(number.Uint()), nil
	case number.CanFloat():
		if math.IsNaN(number.Float()) || math.IsInf(number.Float(), 0) {
			return nil, fmt.Errorf("value is %v, expected a finite number", number.Float())
		}
		return number.Float(), nil
	}

	return nil, fmt.Errorf("value is %T (%v), expected a number", result, result)
}

// addValueToSumMetricDataPoint keeps a point of ints until a float arrives or
// the ints overflow, and of floats from then on. value is an int64 or a
// float64.
func addValueToSumMetricDataPoint(point pmetric.NumberDataPoint, value any) {
	switch v := value.(type) {
	case int64:
		if point.ValueType() == pmetric.NumberDataPointValueTypeDouble {
			point.SetDoubleValue(point.DoubleValue() + float64(v))
			return
		}
		total := point.IntValue()
		if (v > 0 && total > math.MaxInt64-v) || (v < 0 && total < math.MinInt64-v) {
			point.SetDoubleValue(float64(total) + float64(v))
			return
		}
		point.SetIntValue(total + v)
	case float64:
		if point.ValueType() == pmetric.NumberDataPointValueTypeInt {
			point.SetDoubleValue(float64(point.IntValue()) + v)
			return
		}
		point.SetDoubleValue(point.DoubleValue() + v)
	}
}

// addValueToHistogramMetricDataPoint takes value as an int64 or a float64.
func addValueToHistogramMetricDataPoint(point pmetric.HistogramDataPoint, value any) {
	var observed float64
	switch v := value.(type) {
	case int64:
		observed = float64(v)
	case float64:
		observed = v
	}

	point.SetSum(point.Sum() + observed)
	point.SetCount(point.Count() + 1)
	bounds := point.ExplicitBounds()
	bucket := sort.Search(bounds.Len(), func(i int) bool { return bounds.At(i) >= observed })
	counts := point.BucketCounts()
	counts.SetAt(bucket, counts.At(bucket)+1)
}

// appendAttributesFingerprint gives two sources equal fingerprints only when
// the attributes copyAttributesOfSelection would copy from them are stored as
// the same labels.
func appendAttributesFingerprint(buffer []byte, selection []config.Attribute, sourceAttributes pcommon.Map) []byte {
	for _, selected := range selection {
		value, ok := sourceAttributes.Get(selected.Key)
		if !ok {
			continue
		}
		buffer = append(buffer, selected.Key...)
		buffer = append(buffer, 0)
		buffer = appendAttributeValue(buffer, value)
	}
	return buffer
}

// appendAttributeValue appends value as the metrics exporter stores a label:
// its string form, so that 200 and "200" are one data point.
func appendAttributeValue(buffer []byte, value pcommon.Value) []byte {
	lengthAt := len(buffer)
	buffer = append(buffer, 0, 0, 0, 0)
	switch value.Type() {
	case pcommon.ValueTypeStr:
		buffer = append(buffer, value.Str()...)
	case pcommon.ValueTypeInt:
		buffer = strconv.AppendInt(buffer, value.Int(), 10)
	case pcommon.ValueTypeBool:
		buffer = strconv.AppendBool(buffer, value.Bool())
	default:
		buffer = append(buffer, value.AsString()...)
	}
	binary.LittleEndian.PutUint32(buffer[lengthAt:], uint32(len(buffer)-lengthAt-4))
	return buffer
}
