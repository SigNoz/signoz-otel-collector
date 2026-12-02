package metering

import (
	"math"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/goccy/go-json"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.uber.org/zap"

	"github.com/SigNoz/signoz-otel-collector/utils"
)

var sizeTestPieces = []string{
	"a", "key", "signoz.", "value with space", `"`, `\`, "\b", "\f", "\n", "\r", "\t", "<", ">", "&",
	"\x00", "\x1f", "\x7f", "é", "日本", "😀", " ", " ", "\xff", "\xc3", "\xe2\x82", "/", "'", "�",
}

func randomSizeString(rng *rand.Rand) string {
	var sb strings.Builder
	// Most strings are of the common pieces, so that most values are covered.
	pieces := sizeTestPieces[:14]
	if rng.IntN(20) == 0 {
		pieces = sizeTestPieces
	}
	for n := rng.IntN(6); n > 0; n-- {
		sb.WriteString(pieces[rng.IntN(len(pieces))])
	}
	return sb.String()
}

func randomSizeFloat(rng *rand.Rand) float64 {
	switch rng.IntN(10) {
	case 0:
		return math.NaN()
	case 1:
		return math.Inf(1 - 2*rng.IntN(2))
	case 2:
		return float64(rng.Int64N(2000) - 1000)
	case 3:
		return math.Float64frombits(rng.Uint64())
	case 4:
		return float64(rng.Int64()) * 4
	case 5:
		return rng.Float64() * 1e-7
	case 6:
		return rng.Float64() * 1e22
	case 7:
		return 0
	case 8:
		return math.Copysign(0, -1)
	}
	return rng.NormFloat64() * 1000
}

func fillRandomSizeValue(rng *rand.Rand, v pcommon.Value, depth int) {
	kind := rng.IntN(9)
	if depth >= 4 && kind >= 7 {
		kind = 0
	}
	switch kind {
	case 0, 1:
		v.SetStr(randomSizeString(rng))
	case 2:
		v.SetInt(rng.Int64() >> rng.IntN(64) * int64(1-2*rng.IntN(2)))
	case 3:
		v.SetDouble(randomSizeFloat(rng))
	case 4:
		v.SetBool(rng.IntN(2) == 0)
	case 5:
		b := make([]byte, rng.IntN(9))
		for i := range b {
			b[i] = byte(rng.IntN(256))
		}
		v.SetEmptyBytes().FromRaw(b)
	case 6:
		// stays empty
	case 7:
		fillRandomSizeMap(rng, v.SetEmptyMap(), depth+1)
	case 8:
		s := v.SetEmptySlice()
		for n := rng.IntN(4); n > 0; n-- {
			fillRandomSizeValue(rng, s.AppendEmpty(), depth+1)
		}
	}
}

func fillRandomSizeMap(rng *rand.Rand, m pcommon.Map, depth int) {
	for n := rng.IntN(6); n > 0; n-- {
		key := randomSizeString(rng)
		if rng.IntN(8) == 0 {
			key = "signoz." + key
		}
		// PutEmpty replaces a key that exists, so a map with a repeated key
		// is made with AppendEmpty-like calls of the slice below only.
		fillRandomSizeValue(rng, m.PutEmpty(key), depth)
	}
}

// The sizes must equal the length of the text that the encoders write, for
// each value that the size functions cover.
func TestSizeEqualsEncodedLength(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	skip := func(k string) bool { return strings.HasPrefix(k, "signoz.") }
	covered := 0
	const rounds = 200000
	for i := 0; i < rounds; i++ {
		v := pcommon.NewValueEmpty()
		fillRandomSizeMap(rng, v.SetEmptyMap(), 0)

		require.Equal(t, len(v.AsString()), SizeOfValueAsString(v), "as string: %s", v.AsString())

		size, ok := sizeOfJSONMap(v.Map(), true, true, 0, skip)
		if !ok {
			continue
		}
		covered++
		raw := v.Map().AsRaw()
		for k := range raw {
			if skip(k) {
				delete(raw, k)
			}
		}
		utils.SanitizeJSON(raw)
		text, err := json.Marshal(raw)
		require.NoError(t, err)
		require.Equal(t, len(text), size, "sanitized: %s", text)
	}
	require.Greater(t, covered, rounds/4)
}

// A pdata map from the wire can have one key two times. The raw form keeps
// one of them, so the size functions must not cover such a map.
func TestSizeOfMapWithRepeatedKeyIsNotCovered(t *testing.T) {
	logs, err := (&plog.JSONUnmarshaler{}).UnmarshalLogs([]byte(`{"resourceLogs":[{"scopeLogs":[{"logRecords":[{"attributes":[
		{"key":"a","value":{"stringValue":"first"}},{"key":"a","value":{"stringValue":"second value"}}]}]}]}]}`))
	require.NoError(t, err)
	attrs := logs.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().At(0).Attributes()
	require.Equal(t, 2, attrs.Len())

	_, ok := sizeOfJSONMap(attrs, true, true, 0, nil)
	require.False(t, ok)

	text, err := json.Marshal(attrs.AsRaw())
	require.NoError(t, err)
	require.Equal(t, len(text), NewJSONSizer(zap.NewNop()).SizeOfSanitizedMap(attrs))
}

func TestSizeOfFlatNumberStringBoolEqualsEncodedLength(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 4))
	sizer := NewJSONSizer(zap.NewNop(), WithExcludePattern(ExcludeSigNozLLMPricingSpanAttrs)).(*jsonSizer)
	covered := 0
	const rounds = 200000
	for i := 0; i < rounds; i++ {
		m := pcommon.NewMap()
		for n := rng.IntN(8); n > 0; n-- {
			key := randomSizeString(rng)
			if rng.IntN(8) == 0 {
				key = "signoz.gen_ai." + key
			}
			v := m.PutEmpty(key)
			switch rng.IntN(12) {
			case 0, 1, 2, 3:
				v.SetStr(randomSizeString(rng))
			case 4, 5:
				v.SetInt(rng.Int64() >> rng.IntN(64) * int64(1-2*rng.IntN(2)))
			case 6, 7, 8:
				v.SetDouble(randomSizeFloat(rng))
			case 9, 10:
				v.SetBool(rng.IntN(2) == 0)
			default:
				fillRandomSizeValue(rng, v, 3)
			}
		}
		wantN, wantS, wantB := sizer.encodedSizeOfFlatPcommonMapInNumberStringBool(m)
		gotN, gotS, gotB := sizer.SizeOfFlatPcommonMapInNumberStringBool(m)
		require.Equal(t, [3]int{wantN, wantS, wantB}, [3]int{gotN, gotS, gotB}, "%v", m.AsRaw())
		if _, _, _, ok := sizeOfFlatNumberStringBool(m, sizer.excluded); ok {
			covered++
		}
	}
	require.Greater(t, covered, rounds/4)
}
