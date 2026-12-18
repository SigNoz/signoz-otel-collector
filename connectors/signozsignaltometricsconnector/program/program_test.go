package program

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConditionMatchSpan(t *testing.T) {
	span := Span{
		Name:               "POST /pay",
		KindString:         "Server",
		DurationNano:       250_000_000,
		StatusCodeString:   "Error",
		HasError:           true,
		ResponseStatusCode: "500",
		HTTPMethod:         "POST",
		Attributes: map[string]any{
			"http.route":       "/pay",
			"http.status_code": int64(500),
			"retry.count":      "2",
		},
		Resource: map[string]any{"service.name": "checkout"},
	}

	testCases := []struct {
		name       string
		programStr string
		expected   bool
	}{
		{name: "ResourceEquality", programStr: `resource['service.name'] == 'checkout'`, expected: true},
		{name: "In", programStr: `attributes['http.route'] in ['/pay', '/cart']`, expected: true},
		{name: "NotIn", programStr: `not (attributes['http.route'] in ['/pay', '/cart'])`, expected: false},
		{name: "NumberAttribute_GuardedCast", programStr: `attributes['http.status_code'] != nil and float(attributes['http.status_code']) == 500`, expected: true},
		{name: "StringNumberAttribute_GuardedCast", programStr: `attributes['retry.count'] != nil and float(attributes['retry.count']) >= 2`, expected: true},
		{name: "MissingAttribute_GuardedCast_False", programStr: `attributes['db.rows'] != nil and float(attributes['db.rows']) == 1`, expected: false},
		{name: "MissingAttribute_Equality_False", programStr: `attributes['db.system'] == 'mysql'`, expected: false},
		{name: "NotExists", programStr: `resource['service.name'] == 'checkout' and attributes['db.system'] == nil`, expected: true},
		{name: "KindString", programStr: `kind_string == 'Server'`, expected: true},
		{name: "StatusCodeString", programStr: `status_code_string == 'Error'`, expected: true},
		{name: "CalculatedColumns", programStr: `has_error == true and response_status_code == '500' and http_method == 'POST'`, expected: true},
		{name: "Between", programStr: `duration_nano >= 300000000 and duration_nano <= 900000000`, expected: false},
		{name: "Contains", programStr: `name contains 'pay'`, expected: true},
		{name: "Like", programStr: `attributes['http.route'] matches '^/pa.$'`, expected: true},
		{name: "ILike", programStr: `attributes['http.route'] matches '(?i)^/PA.*$'`, expected: true},
		{name: "Or_SecondTrue", programStr: `kind_string == 'Client' or kind_string == 'Server'`, expected: true},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			condition, err := CompileCondition[Span](testCase.programStr)
			require.NoError(t, err)
			require.NotNil(t, condition)

			matched, err := condition.Match(span)
			require.NoError(t, err)
			assert.Equal(t, testCase.expected, matched)
		})
	}
}

func TestConditionMatchLog(t *testing.T) {
	log := Log{
		Body:           "payment failed: card declined",
		SeverityText:   "ERROR",
		SeverityNumber: 17,
		TraceID:        "5b8efff798038103d269b633813fc60c",
		ScopeName:      "payments.client",
		Attributes:     map[string]any{"reason": "card_declined"},
		Resource:       map[string]any{"service.name": "payments"},
	}

	testCases := []struct {
		name       string
		programStr string
		expected   bool
	}{
		{name: "DesignExample", programStr: `resource['service.name'] == 'payments' and severity_text == 'ERROR' and body contains 'payment failed'`, expected: true},
		{name: "SeverityNumber", programStr: `severity_number >= 17`, expected: true},
		{name: "ScopeName", programStr: `scope_name == 'payments.client'`, expected: true},
		{name: "TraceID", programStr: `trace_id != ''`, expected: true},
		{name: "SpanID_Empty", programStr: `span_id != ''`, expected: false},
		{name: "Attribute", programStr: `attributes['reason'] in ['card_declined', 'timeout']`, expected: true},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			condition, err := CompileCondition[Log](testCase.programStr)
			require.NoError(t, err)
			require.NotNil(t, condition)

			matched, err := condition.Match(log)
			require.NoError(t, err)
			assert.Equal(t, testCase.expected, matched)
		})
	}
}

func TestConditionMatchRunTimeError(t *testing.T) {
	span := Span{Attributes: map[string]any{"http.route": "/pay"}}

	testCases := []struct {
		name       string
		programStr string
	}{
		{name: "CastFails", programStr: `float(attributes['http.route']) > 1`},
		{name: "NilResult", programStr: `attributes['http.method']`},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			condition, err := CompileCondition[Span](testCase.programStr)
			require.NoError(t, err)

			_, err = condition.Match(span)
			assert.Error(t, err)
		})
	}
}

func TestCompileCondition(t *testing.T) {
	testCases := []struct {
		name       string
		programStr string
		expectErr  bool
	}{
		{name: "EmptyProgramStr_MatchesAll"},
		{name: "UnknownName_Error", programStr: `service_name == 'checkout'`, expectErr: true},
		{name: "NotBool_Error", programStr: `duration_nano + 1`, expectErr: true},
		{name: "SyntaxError", programStr: `kind_string ==`, expectErr: true},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			condition, err := CompileCondition[Span](testCase.programStr)
			if testCase.expectErr {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)

			matched, err := condition.Match(Span{})
			require.NoError(t, err)
			assert.True(t, matched)
		})
	}
}

func TestValueEval(t *testing.T) {
	span := Span{
		DurationNano: 250_000_000,
		Attributes: map[string]any{
			"http.status_code": int64(500),
			"db.rows":          "12",
			"ratio":            0.25,
		},
	}

	testCases := []struct {
		name       string
		programStr string
		expected   any
	}{
		{name: "IntLiteral_Int64", programStr: `1`, expected: int64(1)},
		{name: "Uint64Field_Int64", programStr: `duration_nano`, expected: int64(250_000_000)},
		{name: "Division_Float64", programStr: `duration_nano / 1e6`, expected: float64(250)},
		{name: "IntCast_Int64", programStr: `int(duration_nano / 1e9)`, expected: int64(0)},
		{name: "StringAttributeCast_Float64", programStr: `float(attributes['db.rows'])`, expected: float64(12)},
		{name: "IntAttribute_Int64", programStr: `attributes['http.status_code']`, expected: int64(500)},
		{name: "DoubleAttribute_Float64", programStr: `attributes['ratio']`, expected: 0.25},
		{name: "Ternary", programStr: `has_error ? 1 : 0`, expected: int64(0)},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			value, err := CompileValue[Span](testCase.programStr)
			require.NoError(t, err)

			out, err := value.Eval(span)
			require.NoError(t, err)
			assert.Equal(t, testCase.expected, out)
		})
	}
}

func TestValueEvalNotNumber(t *testing.T) {
	span := Span{Name: "POST /pay", DurationNano: 250_000_000, Attributes: map[string]any{"http.route": "/pay", "cart.items": int64(0)}}

	testCases := []struct {
		name       string
		programStr string
	}{
		{name: "MissingAttribute_Nil", programStr: `attributes['db.system']`},
		{name: "StringAttribute", programStr: `attributes['http.route']`},
		{name: "DivisionByZero_Infinity", programStr: `duration_nano / attributes['cart.items']`},
		{name: "ZeroDividedByZero_NaN", programStr: `attributes['cart.items'] / attributes['cart.items']`},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			value, err := CompileValue[Span](testCase.programStr)
			require.NoError(t, err)

			_, err = value.Eval(span)
			assert.Error(t, err)
		})
	}
}

func TestValueEvalUint64AboveInt64Range(t *testing.T) {
	value, err := CompileValue[Span](`duration_nano`)
	require.NoError(t, err)
	// What a span that ends one second before it starts has as its duration.
	endBeforeStart := Span{DurationNano: math.MaxUint64 - 999_999_999}

	out, err := value.Eval(endBeforeStart)

	require.NoError(t, err)
	assert.Equal(t, float64(endBeforeStart.DurationNano), out)
}

func TestProgramOnOtherEnv(t *testing.T) {
	condition, err := CompileCondition[Span](`trace_id != ''`)
	require.NoError(t, err)
	value, err := CompileValue[Span](`duration_nano`)
	require.NoError(t, err)

	_, err = condition.Match(Log{TraceID: "0af7651916cd43dd8448eb211c80319c"})
	assert.Error(t, err)
	_, err = value.Eval(Log{SeverityNumber: 9})
	assert.Error(t, err)
}
