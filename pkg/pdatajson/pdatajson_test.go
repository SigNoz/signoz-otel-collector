package pdatajson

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

func TestAppendFloat(t *testing.T) {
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
		{name: "LargestFixed_DecimalAdded", in: 999999, expected: `999999.0`},
		{name: "Million_ExponentDecimalAdded", in: 1e6, expected: `1.0e+06`},
		{name: "LargeFraction_Exponent", in: 1234567.5, expected: `1.2345675e+06`},
		{name: "SmallestFixed_Unchanged", in: 0.0001, expected: `0.0001`},
		{name: "Small_ExponentDecimalAdded", in: 1e-5, expected: `1.0e-05`},
		{name: "SmallFraction_Exponent", in: 2.5e-7, expected: `2.5e-07`},
		{name: "Int64Max_Exponent", in: 1 << 63, expected: `9.223372036854776e+18`},
		{name: "Int64Min_Exponent", in: float64(math.MinInt64), expected: `-9.223372036854776e+18`},
		{name: "UInt64Range_Exponent", in: 1.85e19, expected: `1.85e+19`},
		{name: "Huge_ExponentDecimalAdded", in: 1e300, expected: `1.0e+300`},
		{name: "NaN_Null", in: math.NaN(), expected: `null`},
		{name: "PosInf_Null", in: math.Inf(1), expected: `null`},
		{name: "NegInf_Null", in: math.Inf(-1), expected: `null`},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			assert.Equal(t, testCase.expected, string(appendFloat(nil, testCase.in)))
		})
	}
}

func TestMarshalMap(t *testing.T) {
	testCases := []struct {
		name            string
		build           func(m pcommon.Map)
		skipKeyPrefixes []string
		expected        string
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
			expected: `{"s":"x","i":1,"d":1.0,"b":true,"raw":"aGk=","e":null}`,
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
			expected: `{"nan":null,"inf":null,"k":"v"}`,
		},
		{
			name: "Nested_InsertionOrderAndTyped",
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
			expected: `{"z":{"y":2.5,"x":3},"a":[-1,1.0e+19,{},[]]}`,
		},
		{
			name: "SkipKeyPrefix_TopLevelOnly",
			build: func(m pcommon.Map) {
				m.PutStr("internal.stash", "x")
				m.PutStr("internal.flag", "y")
				m.PutEmptyMap("keep").PutStr("internal.nested", "z")
			},
			skipKeyPrefixes: []string{"internal."},
			expected:        `{"keep":{"internal.nested":"z"}}`,
		},
		{
			name: "SkipKeyPrefix_MultiplePrefixes",
			build: func(m pcommon.Map) {
				m.PutStr("tmp_a", "1")
				m.PutStr("debug.b", "2")
				m.PutStr("tmp", "3")
			},
			skipKeyPrefixes: []string{"tmp_", "debug."},
			expected:        `{"tmp":"3"}`,
		},
		{
			name:            "SkipKeyPrefix_AllSkipped_EmptyObject",
			build:           func(m pcommon.Map) { m.PutStr("drop.me", "x") },
			skipKeyPrefixes: []string{"drop."},
			expected:        `{}`,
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

			assert.Equal(t, testCase.expected, Encoder{SkipTopLevelKeyPrefixes: testCase.skipKeyPrefixes}.MarshalMap(m))
		})
	}
}

func TestMarshalMap_DuplicateKey_WrittenAsIs(t *testing.T) {
	ld, err := (&plog.JSONUnmarshaler{}).UnmarshalLogs([]byte(`{"resourceLogs":[{"scopeLogs":[{"logRecords":[{"attributes":[
		{"key":"a","value":{"stringValue":"first"}},
		{"key":"b","value":{"stringValue":"y"}},
		{"key":"a","value":{"stringValue":"last"}}]}]}]}]}`))
	require.NoError(t, err)
	m := ld.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().At(0).Attributes()
	require.Equal(t, 3, m.Len())

	assert.Equal(t, `{"a":"first","b":"y","a":"last"}`, Encoder{}.MarshalMap(m))
	assert.Equal(t, `{"a":"first"}`, Encoder{}.MarshalPaths(m, map[string]struct{}{"a": {}}))
}

func TestMarshalPaths_SkipTopLevelKeyPrefixes(t *testing.T) {
	m := pcommon.NewMap()
	m.PutStr("internal.stash", "hidden")
	m.PutEmptyMap("internal").PutStr("visible", "nested")
	m.PutEmptyMap("svc").PutStr("internal.flag", "kept")
	m.PutStr("host", "h1")

	testCases := []struct {
		name     string
		paths    map[string]struct{}
		expected string
	}{
		{name: "TopLevelLiteralKey_Skipped", paths: map[string]struct{}{"internal.stash": {}}, expected: `{}`},
		{name: "NestedUnderUnprefixedHead_Kept", paths: map[string]struct{}{"internal.visible": {}}, expected: `{"internal.visible":"nested"}`},
		{name: "PrefixBelowTopLevel_Kept", paths: map[string]struct{}{"svc.internal.flag": {}}, expected: `{"svc.internal.flag":"kept"}`},
		{name: "UnprefixedKey_Kept", paths: map[string]struct{}{"host": {}}, expected: `{"host":"h1"}`},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			got := Encoder{SkipTopLevelKeyPrefixes: []string{"internal."}}.MarshalPaths(m, testCase.paths)

			assert.Equal(t, testCase.expected, got)
		})
	}
}

func TestMarshalMap_MatchesAsRaw(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	for i := 0; i < 2000; i++ {
		m := pcommon.NewMap()
		fillRandomMap(rng, m, 0)

		want, err := encodingjson.Marshal(m.AsRaw())
		require.NoError(t, err)
		got := Encoder{}.MarshalMap(m)

		require.True(t, jsonValuesEqual(decodeJSONNumbers(t, string(want)), decodeJSONNumbers(t, got)),
			"case %d\nwant: %s\ngot:  %s", i, want, got)
	}
}

func TestMarshalMap_DeepNesting_NotLimited(t *testing.T) {
	testCases := []struct {
		name     string
		build    func(m pcommon.Map)
		expected string
	}{
		{
			name: "Objects_2000Levels_Kept",
			build: func(m pcommon.Map) {
				for i := 0; i < 2000; i++ {
					m = m.PutEmptyMap("a")
				}
				m.PutInt("leaf", 1)
			},
			expected: strings.Repeat(`{"a":`, 2000) + `{"leaf":1}` + strings.Repeat("}", 2000),
		},
		{
			name: "Arrays_500Levels_Kept",
			build: func(m pcommon.Map) {
				s := m.PutEmptySlice("a")
				for i := 0; i < 499; i++ {
					s = s.AppendEmpty().SetEmptySlice()
				}
				s.AppendEmpty().SetDouble(2)
			},
			expected: `{"a":` + strings.Repeat("[", 500) + "2.0" + strings.Repeat("]", 500) + "}",
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			m := pcommon.NewMap()
			testCase.build(m)

			assert.Equal(t, testCase.expected, Encoder{}.MarshalMap(m))
		})
	}
}

func TestAppend(t *testing.T) {
	m := pcommon.NewMap()
	m.PutStr("k", "v")
	m.PutDouble("d", 3)
	mv := pcommon.NewValueMap()
	m.CopyTo(mv.Map())
	v := pcommon.NewValueSlice()
	v.Slice().AppendEmpty().SetInt(7)
	v.Slice().AppendEmpty().SetBool(false)

	testCases := []struct {
		name     string
		appendTo func(dst []byte) []byte
		expected string
	}{
		{name: "Map_AppendedAfterPrefix", appendTo: func(dst []byte) []byte { return Encoder{}.AppendMap(dst, m) }, expected: `x={"k":"v","d":3.0}`},
		{name: "Map_SkipTopLevelKeyPrefix", appendTo: func(dst []byte) []byte { return Encoder{SkipTopLevelKeyPrefixes: []string{"k"}}.AppendMap(dst, m) }, expected: `x={"d":3.0}`},
		{name: "MapValue_SkipTopLevelKeyPrefix", appendTo: func(dst []byte) []byte { return Encoder{SkipTopLevelKeyPrefixes: []string{"d"}}.AppendValue(dst, mv) }, expected: `x={"k":"v"}`},
		{name: "Value_AppendedAfterPrefix", appendTo: func(dst []byte) []byte { return Encoder{}.AppendValue(dst, v) }, expected: `x=[7,false]`},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			assert.Equal(t, testCase.expected, string(testCase.appendTo([]byte("x="))))
		})
	}
}

func FuzzAppendString(f *testing.F) {
	for _, s := range []string{"", "plain", "<a>&", "\x00\x1f\x7f", "\u2028\u2029", "é🙂", "\xff\xfe", "a\xc3", `"\`} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		want, err := json.Marshal(s)
		require.NoError(t, err)
		var wantStr, gotStr string
		require.NoError(t, encodingjson.Unmarshal(want, &wantStr))
		require.NoError(t, encodingjson.Unmarshal(appendString(nil, s), &gotStr))
		assert.Equal(t, wantStr, gotStr)
	})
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
		v.SetDouble([]float64{0, 1, -1, 2.5, 1e-7, 1e19, -9.3e18, 1.5e300, 1e6, 1e-5, rng.NormFloat64() * 1e6}[rng.IntN(11)])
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
