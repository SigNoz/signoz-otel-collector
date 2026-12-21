package signozsignaltometricsconnector

import (
	"math"
	"testing"

	"github.com/SigNoz/signoz-semantic-conventions/gen/go/sigsemconv"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/config/configoptional"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.uber.org/zap"

	"github.com/SigNoz/signoz-otel-collector/connectors/signozsignaltometricsconnector/config"
	"github.com/SigNoz/signoz-otel-collector/connectors/signozsignaltometricsconnector/programenv"
)

func TestAggregateOneIntoMetricsAttributes(t *testing.T) {
	testCases := []struct {
		name             string
		attributes       []config.Attribute
		spanAttributes   map[string]any
		expectedMeasured bool
		expectedOnPoint  map[string]any
	}{
		{
			name:             "NoAttributes_CollectorIDOnly",
			spanAttributes:   map[string]any{"http.route": "/pay"},
			expectedMeasured: true,
			expectedOnPoint:  map[string]any{"signoz.collector.id": "collector-1"},
		},
		{
			name:             "Required_Present",
			attributes:       []config.Attribute{{Key: "http.route"}},
			spanAttributes:   map[string]any{"http.route": "/cart", "http.method": "GET"},
			expectedMeasured: true,
			expectedOnPoint:  map[string]any{"http.route": "/cart", "signoz.collector.id": "collector-1"},
		},
		{
			name:             "Required_Missing_NotMeasured",
			attributes:       []config.Attribute{{Key: "http.route"}},
			spanAttributes:   map[string]any{"http.method": "GET"},
			expectedMeasured: false,
		},
		{
			name:             "Optional_Missing_LeftOff",
			attributes:       []config.Attribute{{Key: "db.system", Optional: true}},
			spanAttributes:   map[string]any{"http.method": "POST"},
			expectedMeasured: true,
			expectedOnPoint:  map[string]any{"signoz.collector.id": "collector-1"},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			definition, err := compileDefinition[programenv.Span](config.MetricDefinition{
				Name:       "signoz.derived.span.count",
				Attributes: testCase.attributes,
				Sum:        configoptional.Some(config.Sum{Value: "1"}),
			})
			require.NoError(t, err)
			spanAttributes := pcommon.NewMap()
			require.NoError(t, spanAttributes.FromRaw(testCase.spanAttributes))
			aggregator := newAggregator([]compiledDefinition{definition}, sigsemconv.SigNozCollectorID("collector-1"), zap.NewNop())

			aggregator.aggregateOneIntoMetrics(programenv.Span{}, spanAttributes, pcommon.NewMap())

			if !testCase.expectedMeasured {
				assert.Equal(t, 0, aggregator.metrics.DataPointCount())
				return
			}
			require.Equal(t, 1, aggregator.metrics.DataPointCount())
			point := aggregator.metrics.ResourceMetrics().At(0).ScopeMetrics().At(0).Metrics().At(0).Sum().DataPoints().At(0)
			assert.Equal(t, testCase.expectedOnPoint, point.Attributes().AsRaw())
		})
	}
}

func TestAggregateOneIntoMetricsResourceAttributes(t *testing.T) {
	testCases := []struct {
		name                      string
		includeResourceAttributes []config.Attribute
		resources                 []map[string]any
		expected                  []map[string]any
	}{
		{
			name:      "EmptyList_None",
			resources: []map[string]any{{"service.name": "checkout", "k8s.pod.name": "checkout-7d9f"}},
			expected:  []map[string]any{{}},
		},
		{
			name:                      "Named_OnlyThose",
			includeResourceAttributes: []config.Attribute{{Key: "service.name"}, {Key: "cloud.region"}},
			resources:                 []map[string]any{{"service.name": "checkout", "k8s.pod.name": "checkout-7d9f"}},
			expected:                  []map[string]any{{"service.name": "checkout"}},
		},
		{
			name:                      "UnselectedAttributeDiffers_OneResource",
			includeResourceAttributes: []config.Attribute{{Key: "service.name"}},
			resources: []map[string]any{
				{"service.name": "payments", "k8s.pod.name": "payments-5c4b"},
				{"service.name": "payments", "k8s.pod.name": "payments-9a1e"},
			},
			expected: []map[string]any{{"service.name": "payments"}},
		},
		{
			name:                      "SelectedAttributeDiffers_TwoResources",
			includeResourceAttributes: []config.Attribute{{Key: "service.name"}},
			resources:                 []map[string]any{{"service.name": "cart"}, {"service.name": "search"}},
			expected:                  []map[string]any{{"service.name": "cart"}, {"service.name": "search"}},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			definition, err := compileDefinition[programenv.Span](config.MetricDefinition{
				Name:                      "signoz.derived.span.count",
				IncludeResourceAttributes: testCase.includeResourceAttributes,
				Sum:                       configoptional.Some(config.Sum{Value: "1"}),
			})
			require.NoError(t, err)
			aggregator := newAggregator([]compiledDefinition{definition}, sigsemconv.SigNozCollectorID("collector-1"), zap.NewNop())

			for _, resource := range testCase.resources {
				spanResourceAttributes := pcommon.NewMap()
				require.NoError(t, spanResourceAttributes.FromRaw(resource))
				aggregator.aggregateOneIntoMetrics(programenv.Span{}, pcommon.NewMap(), spanResourceAttributes)
			}

			actual := make([]map[string]any, 0, aggregator.metrics.ResourceMetrics().Len())
			for _, resourceMetrics := range aggregator.metrics.ResourceMetrics().All() {
				actual = append(actual, resourceMetrics.Resource().Attributes().AsRaw())
			}
			assert.Equal(t, testCase.expected, actual)
		})
	}
}

func TestAggregateOneIntoMetricsSumValueTypes(t *testing.T) {
	testCases := []struct {
		name              string
		values            []any
		expectedValueType pmetric.NumberDataPointValueType
		expectedInt       int64
		expectedDouble    float64
	}{
		{
			name:              "IntsOnly_IntPoint",
			values:            []any{int64(2), int64(3)},
			expectedValueType: pmetric.NumberDataPointValueTypeInt,
			expectedInt:       5,
		},
		{
			name:              "DoublesOnly_DoublePoint",
			values:            []any{1.5, 2.25},
			expectedValueType: pmetric.NumberDataPointValueTypeDouble,
			expectedDouble:    3.75,
		},
		{
			name:              "IntThenDouble_BecomesDoublePoint",
			values:            []any{int64(2), 0.5, int64(3)},
			expectedValueType: pmetric.NumberDataPointValueTypeDouble,
			expectedDouble:    5.5,
		},
		{
			name:              "IntsOverflow_BecomesDoublePoint",
			values:            []any{int64(math.MaxInt64), int64(math.MaxInt64)},
			expectedValueType: pmetric.NumberDataPointValueTypeDouble,
			expectedDouble:    2 * float64(math.MaxInt64),
		},
		{
			name:              "DoubleThenInt_StaysDoublePoint",
			values:            []any{1.5, int64(2)},
			expectedValueType: pmetric.NumberDataPointValueTypeDouble,
			expectedDouble:    3.5,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			definition, err := compileDefinition[programenv.Span](config.MetricDefinition{
				Name: "signoz.derived.order.amount",
				Sum:  configoptional.Some(config.Sum{Value: "attributes['amount']"}),
			})
			require.NoError(t, err)
			aggregator := newAggregator([]compiledDefinition{definition}, sigsemconv.SigNozCollectorID("collector-1"), zap.NewNop())

			for _, value := range testCase.values {
				aggregator.aggregateOneIntoMetrics(programenv.Span{Attributes: map[string]any{"amount": value}}, pcommon.NewMap(), pcommon.NewMap())
			}

			require.Equal(t, 1, aggregator.metrics.DataPointCount())
			point := aggregator.metrics.ResourceMetrics().At(0).ScopeMetrics().At(0).Metrics().At(0).Sum().DataPoints().At(0)
			assert.Equal(t, testCase.expectedValueType, point.ValueType())
			assert.Equal(t, testCase.expectedInt, point.IntValue())
			assert.InDelta(t, testCase.expectedDouble, point.DoubleValue(), 0)
		})
	}
}

func TestAggregateOneIntoMetricsHistogramBuckets(t *testing.T) {
	testCases := []struct {
		name           string
		values         []any
		expectedCounts []uint64
		expectedSum    float64
	}{
		{name: "BelowFirstBound", values: []any{int64(5)}, expectedCounts: []uint64{1, 0, 0}, expectedSum: 5},
		{name: "OnBound_LowerBucket", values: []any{int64(10), 100.0}, expectedCounts: []uint64{1, 1, 0}, expectedSum: 110},
		{name: "JustOverBound_UpperBucket", values: []any{10.5}, expectedCounts: []uint64{0, 1, 0}, expectedSum: 10.5},
		{name: "OverLastBound", values: []any{int64(101), 2500.0}, expectedCounts: []uint64{0, 0, 2}, expectedSum: 2601},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			definition, err := compileDefinition[programenv.Span](config.MetricDefinition{
				Name:      "signoz.derived.payload.size",
				Histogram: configoptional.Some(config.Histogram{Buckets: []float64{10, 100}, Value: "attributes['size']"}),
			})
			require.NoError(t, err)
			aggregator := newAggregator([]compiledDefinition{definition}, sigsemconv.SigNozCollectorID("collector-1"), zap.NewNop())

			for _, value := range testCase.values {
				aggregator.aggregateOneIntoMetrics(programenv.Span{Attributes: map[string]any{"size": value}}, pcommon.NewMap(), pcommon.NewMap())
			}

			require.Equal(t, 1, aggregator.metrics.DataPointCount())
			point := aggregator.metrics.ResourceMetrics().At(0).ScopeMetrics().At(0).Metrics().At(0).Histogram().DataPoints().At(0)
			assert.Equal(t, testCase.expectedCounts, point.BucketCounts().AsRaw())
			assert.Equal(t, uint64(len(testCase.values)), point.Count())
			assert.InDelta(t, testCase.expectedSum, point.Sum(), 0)
		})
	}
}

func TestAppendAttributesFingerprint(t *testing.T) {
	testCases := []struct {
		name            string
		leftAttributes  []config.Attribute
		leftSpan        map[string]any
		rightAttributes []config.Attribute
		rightSpan       map[string]any
		expectedEqual   bool
	}{
		{
			name:            "StringAndIntOfSameText_Equal",
			leftAttributes:  []config.Attribute{{Key: "http.status_code"}},
			leftSpan:        map[string]any{"http.status_code": "200"},
			rightAttributes: []config.Attribute{{Key: "http.status_code"}},
			rightSpan:       map[string]any{"http.status_code": int64(200)},
			expectedEqual:   true,
		},
		{
			name:            "IntAndDoubleOfSameNumber_Equal",
			leftAttributes:  []config.Attribute{{Key: "retry.count"}},
			leftSpan:        map[string]any{"retry.count": int64(3)},
			rightAttributes: []config.Attribute{{Key: "retry.count"}},
			rightSpan:       map[string]any{"retry.count": 3.0},
			expectedEqual:   true,
		},
		{
			name:            "BoolAndStringOfSameText_Equal",
			leftAttributes:  []config.Attribute{{Key: "cache.hit"}},
			leftSpan:        map[string]any{"cache.hit": true},
			rightAttributes: []config.Attribute{{Key: "cache.hit"}},
			rightSpan:       map[string]any{"cache.hit": "true"},
			expectedEqual:   true,
		},
		{
			name:            "ValueHoldingTheNextEntry_NotEqual",
			leftAttributes:  []config.Attribute{{Key: "db.name", Optional: true}, {Key: "db.system", Optional: true}},
			leftSpan:        map[string]any{"db.name": "orders", "db.system": "mysql"},
			rightAttributes: []config.Attribute{{Key: "db.name", Optional: true}, {Key: "db.system", Optional: true}},
			rightSpan:       map[string]any{"db.name": "ordersdb.system\x00mysql"},
			expectedEqual:   false,
		},
		{
			name:            "OptionalMissingAndOptionalEmptyString_NotEqual",
			leftAttributes:  []config.Attribute{{Key: "region", Optional: true}},
			leftSpan:        map[string]any{},
			rightAttributes: []config.Attribute{{Key: "region", Optional: true}},
			rightSpan:       map[string]any{"region": ""},
			expectedEqual:   false,
		},
		{
			name:            "EntriesInDifferentOrder_Equal",
			leftAttributes:  []config.Attribute{{Key: "db.system"}, {Key: "db.name"}},
			leftSpan:        map[string]any{"db.system": "mysql", "db.name": "orders"},
			rightAttributes: []config.Attribute{{Key: "db.name"}, {Key: "db.system"}},
			rightSpan:       map[string]any{"db.system": "mysql", "db.name": "orders"},
			expectedEqual:   true,
		},
	}

	computeFingerprint := func(t *testing.T, attributes []config.Attribute, span map[string]any) string {
		t.Helper()
		definition, err := compileDefinition[programenv.Span](config.MetricDefinition{
			Name:       "signoz.derived.span.count",
			Attributes: attributes,
			Sum:        configoptional.Some(config.Sum{Value: "1"}),
		})
		require.NoError(t, err)
		spanAttributes := pcommon.NewMap()
		require.NoError(t, spanAttributes.FromRaw(span))
		return string(appendAttributesFingerprint(nil, definition.selectedAttributes, spanAttributes))
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			left := computeFingerprint(t, testCase.leftAttributes, testCase.leftSpan)
			right := computeFingerprint(t, testCase.rightAttributes, testCase.rightSpan)

			assert.Equal(t, testCase.expectedEqual, left == right)
		})
	}
}

func TestConvertToNumber(t *testing.T) {
	testCases := []struct {
		name          string
		result        any
		expected      any
		expectedError string
	}{
		{name: "Int_Int64", result: 3, expected: int64(3)},
		{name: "Int32_Int64", result: int32(-3), expected: int64(-3)},
		{name: "Uint64_Int64", result: uint64(250_000_000), expected: int64(250_000_000)},
		// What a span that ends one second before it starts has as its duration.
		{name: "Uint64AboveInt64Range_Float64", result: uint64(math.MaxUint64 - 999_999_999), expected: float64(math.MaxUint64 - 999_999_999)},
		{name: "Float32_Float64", result: float32(0.5), expected: 0.5},
		{name: "Float64", result: 0.25, expected: 0.25},
		{name: "NaN_Error", result: math.NaN(), expectedError: "expected a finite number"},
		{name: "Infinity_Error", result: math.Inf(1), expectedError: "expected a finite number"},
		{name: "String_Error", result: "12", expectedError: "expected a number"},
		{name: "Bool_Error", result: true, expectedError: "expected a number"},
		{name: "Nil_Error", result: nil, expectedError: "expected a number"},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			number, err := convertToNumber(testCase.result)

			if testCase.expectedError != "" {
				assert.ErrorContains(t, err, testCase.expectedError)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, testCase.expected, number)
		})
	}
}
