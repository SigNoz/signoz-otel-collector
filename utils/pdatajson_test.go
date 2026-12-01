package utils

import (
	"bytes"
	encodingjson "encoding/json"
	"math"
	"math/rand/v2"
	"strconv"
	"strings"
	"testing"

	"github.com/goccy/go-json"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
)

func TestAppendJSONFloat(t *testing.T) {
	testCases := []struct {
		name     string
		in       float64
		expected string
	}{
		{name: "Whole_DecimalAdded", in: 1, expected: `1.0`},
		{name: "WholeNegative_DecimalAdded", in: -200, expected: `-200.0`},
		{name: "Zero_DecimalAdded", in: 0, expected: `0.0`},
		{name: "NegativeZero_DecimalAdded", in: math.Copysign(0, -1), expected: `-0.0`},
		{name: "Fraction_Unchanged", in: 2.5, expected: `2.5`},
		{name: "Tiny_Exponent", in: 1e-7, expected: `1e-07`},
		{name: "SmallestFixed_Unchanged", in: 0.000001, expected: `0.000001`},
		{name: "LargestBelowInt64Max_DecimalAdded", in: math.Nextafter(1<<63, 0), expected: `9223372036854775000.0`},
		{name: "Int64Max_Exponent", in: 1 << 63, expected: `9.223372036854776e+18`},
		{name: "Int64Min_Exponent", in: float64(math.MinInt64), expected: `-9.223372036854776e+18`},
		{name: "UInt64Range_Exponent", in: 1.85e19, expected: `1.85e+19`},
		{name: "BelowInt64_Exponent", in: -9.3e18, expected: `-9.3e+18`},
		{name: "Huge_Exponent", in: 1.5e300, expected: `1.5e+300`},
		{name: "NaN_Null", in: math.NaN(), expected: `null`},
		{name: "PosInf_Null", in: math.Inf(1), expected: `null`},
		{name: "NegInf_Null", in: math.Inf(-1), expected: `null`},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			assert.Equal(t, testCase.expected, string(appendJSONFloat(nil, testCase.in)))
		})
	}
}

func TestMapJSON(t *testing.T) {
	testCases := []struct {
		name        string
		build       func(m pcommon.Map)
		excludeKeys []string
		expected    string
	}{
		{name: "Empty_EmptyObject", build: func(pcommon.Map) {}, expected: `{}`},
		{
			name: "Scalars_Typed",
			build: func(m pcommon.Map) {
				m.PutStr("s", "x")
				m.PutInt("i", 1)
				m.PutDouble("d", 1)
				m.PutBool("b", true)
				m.PutEmptyBytes("raw").FromRaw([]byte("hi"))
				m.PutEmpty("e")
			},
			expected: `{"b":true,"d":1.0,"e":null,"i":1,"raw":"aGk=","s":"x"}`,
		},
		{
			name: "Int64Bounds_Unchanged",
			build: func(m pcommon.Map) {
				m.PutInt("max", math.MaxInt64)
				m.PutInt("min", math.MinInt64)
			},
			expected: `{"max":9223372036854775807,"min":-9223372036854775808}`,
		},
		{
			name: "NaNInf_Null",
			build: func(m pcommon.Map) {
				m.PutDouble("nan", math.NaN())
				m.PutDouble("inf", math.Inf(-1))
				m.PutStr("k", "v")
			},
			expected: `{"inf":null,"k":"v","nan":null}`,
		},
		{
			name: "Nested_SortedAndTyped",
			build: func(m pcommon.Map) {
				n := m.PutEmptyMap("z")
				n.PutDouble("y", 2.5)
				n.PutInt("x", 3)
				s := m.PutEmptySlice("a")
				s.AppendEmpty().SetInt(-1)
				s.AppendEmpty().SetDouble(1e19)
				s.AppendEmpty().SetEmptyMap()
				s.AppendEmpty().SetEmptySlice()
			},
			expected: `{"a":[-1,1e+19,{},[]],"z":{"x":3,"y":2.5}}`,
		},
		{
			name: "ExcludeKeys_TopLevelOnly",
			build: func(m pcommon.Map) {
				m.PutStr("drop", "x")
				m.PutEmptyMap("keep").PutStr("drop", "y")
			},
			excludeKeys: []string{"drop"},
			expected:    `{"keep":{"drop":"y"}}`,
		},
		{
			name:        "ExcludeKeys_AllExcluded_EmptyObject",
			build:       func(m pcommon.Map) { m.PutStr("drop", "x") },
			excludeKeys: []string{"drop"},
			expected:    `{}`,
		},
		{
			name:     "Strings_Escaped",
			build:    func(m pcommon.Map) { m.PutStr("s", "<a>&\"\\\t\n\r\x01\u2028\u2029\u00e9\U0001f642\xff") },
			expected: `{"s":"\u003ca\u003e\u0026\"\\\t\n\r\u0001\u2028\u2029é🙂\ufffd"}`,
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			m := pcommon.NewMap()
			testCase.build(m)

			assert.Equal(t, testCase.expected, MapJSON(m, testCase.excludeKeys...))
		})
	}
}

func TestMapJSON_DuplicateKey_LastWins(t *testing.T) {
	ld, err := (&plog.JSONUnmarshaler{}).UnmarshalLogs([]byte(`{"resourceLogs":[{"scopeLogs":[{"logRecords":[{"attributes":[
		{"key":"a","value":{"stringValue":"first"}},
		{"key":"b","value":{"stringValue":"y"}},
		{"key":"a","value":{"stringValue":"last"}}]}]}]}]}`))
	require.NoError(t, err)
	m := ld.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().At(0).Attributes()
	require.Equal(t, 3, m.Len())

	assert.Equal(t, `{"a":"last","b":"y"}`, MapJSON(m))
	assert.Equal(t, `{"a":"last"}`, PromotedPathsJSON(m, map[string]struct{}{"a": {}}))
}

func TestMapJSONDepthLimits(t *testing.T) {
	testCases := []struct {
		name         string
		in           func() map[string]any
		wantDepth    int
		wantArrayRun int
		wantDeepest  any
	}{
		{
			name:        "Objects_AtDepthLimit_Unchanged",
			in:          func() map[string]any { return nestMaps(1000, map[string]any{"leaf": int64(1)}) },
			wantDepth:   1000,
			wantDeepest: encodingjson.Number("1"),
		},
		{
			name:        "Objects_PastDepthLimit_DeepestObjectStringified",
			in:          func() map[string]any { return nestMaps(1001, map[string]any{"leaf": int64(1)}) },
			wantDepth:   1000,
			wantDeepest: `{"leaf":1}`,
		},
		{
			name:        "Objects_FarPastDepthLimit_RemainderStringifiedOnce",
			in:          func() map[string]any { return nestMaps(1003, map[string]any{"leaf": 2.0}) },
			wantDepth:   1000,
			wantDeepest: `{"a":{"a":{"leaf":2.0}}}`,
		},
		{
			name:         "Arrays_AtArrayLimit_Unchanged",
			in:           func() map[string]any { return map[string]any{"a": nestSlices(128, int64(1))} },
			wantDepth:    129,
			wantArrayRun: 128,
			wantDeepest:  encodingjson.Number("1"),
		},
		{
			name:         "Arrays_PastArrayLimit_InnermostStringified",
			in:           func() map[string]any { return map[string]any{"a": nestSlices(130, int64(1))} },
			wantDepth:    129,
			wantArrayRun: 128,
			wantDeepest:  `[[1]]`,
		},
		{
			name: "Arrays_RunResetsInsideObject_Unchanged",
			in: func() map[string]any {
				return map[string]any{"a": nestSlices(100, map[string]any{"b": nestSlices(100, int64(1))})}
			},
			wantDepth:    202,
			wantArrayRun: 100,
			wantDeepest:  encodingjson.Number("1"),
		},
		{
			name: "Stringified_SubtreeFloatsSanitized",
			in: func() map[string]any {
				return map[string]any{"a": nestSlices(129, map[string]any{"nan": math.NaN(), "big": 1e20})}
			},
			wantDepth:    129,
			wantArrayRun: 128,
			wantDeepest:  `[{"big":1e+20,"nan":null}]`,
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			m := pcommon.NewMap()
			require.NoError(t, m.FromRaw(testCase.in()))

			got := decodeJSONNumbers(t, MapJSON(m))

			depth, arrayRun, deepest := jsonShape(got, 0)
			assert.Equal(t, testCase.wantDepth, depth, "depth")
			assert.Equal(t, testCase.wantArrayRun, arrayRun, "array run")
			assert.Equal(t, testCase.wantDeepest, deepest, "deepest value")
		})
	}
}

func TestMapJSONMatchesSanitizeJSON(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	for i := 0; i < 2000; i++ {
		m := pcommon.NewMap()
		fillRandomMap(rng, m, 0)

		legacy, err := json.Marshal(SanitizeJSON(m.AsRaw()))
		require.NoError(t, err)
		got := MapJSON(m)

		require.True(t, jsonValuesEqual(decodeJSONNumbers(t, string(legacy)), decodeJSONNumbers(t, got)),
			"case %d\nlegacy: %s\ngot:    %s", i, legacy, got)
	}
}

func FuzzAppendJSONString(f *testing.F) {
	for _, s := range []string{"", "plain", "<a>&", "\x00\x1f\x7f", "\u2028\u2029", "é🙂", "\xff\xfe", "a\xc3", `"\`} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		want, err := json.Marshal(s)
		require.NoError(t, err)
		var wantStr, gotStr string
		require.NoError(t, encodingjson.Unmarshal(want, &wantStr))
		require.NoError(t, encodingjson.Unmarshal(appendJSONString(nil, s), &gotStr))
		assert.Equal(t, wantStr, gotStr)
	})
}

func TestPromotedPathsJSON_DepthLimitAppliesAtSourceDepth(t *testing.T) {
	m := pcommon.NewMap()
	require.NoError(t, m.FromRaw(map[string]any{"a": map[string]any{"b": nestSlices(130, int64(1))}}))

	got := decodeJSONNumbers(t, PromotedPathsJSON(m, map[string]struct{}{"a.b": {}}))

	_, arrayRun, deepest := jsonShape(got, 0)
	assert.Equal(t, 128, arrayRun)
	assert.Equal(t, `[[1]]`, deepest)
}

func decodeJSONNumbers(t *testing.T, s string) any {
	t.Helper()
	dec := encodingjson.NewDecoder(strings.NewReader(s))
	dec.UseNumber()
	var v any
	require.NoError(t, dec.Decode(&v))
	return v
}

func jsonValuesEqual(a, b any) bool {
	switch av := a.(type) {
	case map[string]any:
		bv, ok := b.(map[string]any)
		if !ok || len(av) != len(bv) {
			return false
		}
		for k, v := range av {
			if !jsonValuesEqual(v, bv[k]) {
				return false
			}
		}
		return true
	case []any:
		bv, ok := b.([]any)
		if !ok || len(av) != len(bv) {
			return false
		}
		for i := range av {
			if !jsonValuesEqual(av[i], bv[i]) {
				return false
			}
		}
		return true
	case encodingjson.Number:
		bv, ok := b.(encodingjson.Number)
		if !ok {
			return false
		}
		if av == bv {
			return true
		}
		af, aErr := strconv.ParseFloat(string(av), 64)
		bf, bErr := strconv.ParseFloat(string(bv), 64)
		return aErr == nil && bErr == nil && af == bf
	case string:
		bv, ok := b.(string)
		if !ok {
			return false
		}
		if av == bv {
			return true
		}
		var ad, bd any
		if !jsonDecodes(av, &ad) || !jsonDecodes(bv, &bd) {
			return false
		}
		return jsonValuesEqual(ad, bd)
	default:
		return a == b
	}
}

func jsonDecodes(s string, v *any) bool {
	dec := encodingjson.NewDecoder(bytes.NewReader([]byte(s)))
	dec.UseNumber()
	return dec.Decode(v) == nil
}

func fillRandomMap(rng *rand.Rand, m pcommon.Map, depth int) {
	for i, n := 0, rng.IntN(6); i < n; i++ {
		fillRandomValue(rng, m.PutEmpty(randomKey(rng)), depth+1)
	}
}

func fillRandomValue(rng *rand.Rand, v pcommon.Value, depth int) {
	kind := rng.IntN(9)
	if depth > 4 && kind >= 7 {
		kind = rng.IntN(7)
	}
	switch kind {
	case 0:
		v.SetStr(randomKey(rng) + "<&\u2028\xff")
	case 1:
		v.SetInt([]int64{0, 1, -1, math.MaxInt64, math.MinInt64, rng.Int64()}[rng.IntN(6)])
	case 2:
		v.SetDouble([]float64{0, 1, -1, 2.5, 1e-7, 1e19, -9.3e18, 1.5e300, math.NaN(), math.Inf(1), rng.NormFloat64() * 1e6}[rng.IntN(11)])
	case 3:
		v.SetBool(rng.IntN(2) == 0)
	case 4:
		v.SetEmptyBytes().FromRaw([]byte(randomKey(rng)))
	case 5:
		v.SetStr("")
	case 6:
	case 7:
		fillRandomMap(rng, v.SetEmptyMap(), depth)
	case 8:
		s := v.SetEmptySlice()
		for i, n := 0, rng.IntN(4); i < n; i++ {
			fillRandomValue(rng, s.AppendEmpty(), depth+1)
		}
	}
}

func randomKey(rng *rand.Rand) string {
	return []string{"a", "b", "c", "a.b", "msg", "é", "<k>"}[rng.IntN(7)]
}

func benchmarkBody() pcommon.Map {
	m := pcommon.NewMap()
	for _, k := range []string{"msg", "level", "logger", "thread", "trace", "user", "path", "method", "ip", "agent"} {
		m.PutStr(k, "some value for "+k)
	}
	for _, k := range []string{"status", "bytes", "port", "retries"} {
		m.PutInt(k, 200)
	}
	for _, k := range []string{"latency", "ratio", "cpu"} {
		m.PutDouble(k, 12.5)
	}
	m.PutBool("ok", true)
	req := m.PutEmptyMap("request")
	req.PutStr("host", "api.example.com")
	req.PutInt("size", 512)
	req.PutEmptyMap("headers").PutStr("content-type", "application/json")
	s := m.PutEmptySlice("tags")
	for i := 0; i < 5; i++ {
		s.AppendEmpty().SetStr("tag")
	}
	return m
}

func BenchmarkBodyJSON(b *testing.B) {
	m := benchmarkBody()
	paths := map[string]struct{}{"request.host": {}, "status": {}}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = MapJSON(m)
		_ = PromotedPathsJSON(m, paths)
	}
}
