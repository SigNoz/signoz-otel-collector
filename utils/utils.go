package utils

import (
	"encoding/hex"
	encodingjson "encoding/json"
	"math"
	"runtime"
	"strconv"
	"strings"

	"github.com/goccy/go-json"
	"go.opentelemetry.io/collector/pdata/pcommon"
)

func TraceIDToHexOrEmptyString(traceID pcommon.TraceID) string {
	if !traceID.IsEmpty() {
		return hex.EncodeToString(traceID[:])
	}
	return ""
}

func SpanIDToHexOrEmptyString(spanID pcommon.SpanID) string {
	if !spanID.IsEmpty() {
		return hex.EncodeToString(spanID[:])
	}
	return ""
}

func IsValidFloat(value float64) bool {
	// Check for NaN, +/-Inf
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}

const (
	// ClickHouse rejects JSON text nested 1024 levels deep, and 149 directly nested arrays.
	maxJSONDepth      = 1000
	maxJSONArrayDepth = 128
)

// SanitizeJSON rewrites, in place, the values ClickHouse rejects in JSON text:
// NaN/Inf become null (encoding/json errors out on them), float64 values outside the Int64 range
// are written in exponent form, since Go prints them as integer literals ClickHouse cannot store,
// and maps or slices nested past maxJSONDepth, or slices past maxJSONArrayDepth, become their JSON text.
func SanitizeJSON(v any) any {
	return sanitizeJSON(v, 0, 0, true)
}

func sanitizeJSON(v any, depth, arrayDepth int, limitDepth bool) any {
	switch val := v.(type) {
	case float64:
		if !IsValidFloat(val) {
			return nil
		}
		if val >= 1<<63 || val <= -(1<<63) {
			return json.Number(strconv.FormatFloat(val, 'e', -1, 64))
		}
		return val
	case map[string]any:
		if limitDepth && depth >= maxJSONDepth {
			return jsonText(val)
		}
		for k, vv := range val {
			val[k] = sanitizeJSON(vv, depth+1, 0, limitDepth)
		}
		return val
	case []any:
		if limitDepth && (depth >= maxJSONDepth || arrayDepth >= maxJSONArrayDepth) {
			return jsonText(val)
		}
		for i, vv := range val {
			val[i] = sanitizeJSON(vv, depth+1, arrayDepth+1, limitDepth)
		}
		return val
	default:
		return v
	}
}

// SanitizeMap applies SanitizeJSON to m in place, but leaves floats outside the Int64 range as doubles:
// their exponent form only exists in JSON text. NaN/Inf map entries are removed; NaN/Inf slice elements become empty values.
func SanitizeMap(m pcommon.Map) {
	sanitizeMap(m, 0)
}

// SanitizeValue is SanitizeMap for a single value. A NaN/Inf v becomes an empty value.
func SanitizeValue(v pcommon.Value) {
	sanitizeValue(v, 0, 0)
}

const linearDuplicateScanLimit = 32

func sanitizeMap(m pcommon.Map, depth int) {
	removeDuplicateKeys(m)
	m.RemoveIf(func(_ string, v pcommon.Value) bool {
		if v.Type() == pcommon.ValueTypeDouble && !IsValidFloat(v.Double()) {
			return true
		}
		sanitizeValue(v, depth+1, 0)
		return false
	})
}

func removeDuplicateKeys(m pcommon.Map) {
	if !hasDuplicateKeys(m) {
		return
	}
	last := make(map[string]int, m.Len())
	i := 0
	for k := range m.All() {
		last[k] = i
		i++
	}
	i = 0
	m.RemoveIf(func(k string, _ pcommon.Value) bool {
		remove := last[k] != i
		i++
		return remove
	})
}

func hasDuplicateKeys(m pcommon.Map) bool {
	n := m.Len()
	if n < 2 {
		return false
	}
	if n <= linearDuplicateScanLimit {
		for k, v := range m.All() {
			if first, _ := m.Get(k); first != v {
				return true
			}
		}
		return false
	}
	seen := make(map[string]struct{}, n)
	for k := range m.All() {
		if _, ok := seen[k]; ok {
			return true
		}
		seen[k] = struct{}{}
	}
	return false
}

func sanitizeValue(v pcommon.Value, depth, arrayDepth int) {
	switch v.Type() {
	case pcommon.ValueTypeDouble:
		if !IsValidFloat(v.Double()) {
			pcommon.NewValueEmpty().CopyTo(v)
		}
	case pcommon.ValueTypeMap:
		if depth >= maxJSONDepth {
			v.SetStr(jsonText(v.Map().AsRaw()))
			return
		}
		sanitizeMap(v.Map(), depth)
	case pcommon.ValueTypeSlice:
		if depth >= maxJSONDepth || arrayDepth >= maxJSONArrayDepth {
			v.SetStr(jsonText(v.Slice().AsRaw()))
			return
		}
		s := v.Slice()
		for i := 0; i < s.Len(); i++ {
			sanitizeValue(s.At(i), depth+1, arrayDepth+1)
		}
	}
}

func jsonText(v any) string {
	b, err := json.Marshal(sanitizeJSON(v, 0, 0, false))
	if err != nil {
		return ""
	}
	return string(b)
}

type TagType string

const (
	TagTypeAttribute TagType = "tag"
	TagTypeScope     TagType = "scope"
	TagTypeResource  TagType = "resource"

	TagTypeSpanField TagType = "spanfield"
	TagTypeLogField  TagType = "logfield"
	TagTypeBodyField TagType = "body"
)

func (t TagType) String() string {
	return string(t)
}

type FieldDataType string

const (
	FieldDataTypeString       FieldDataType = "string"
	FieldDataTypeFloat64      FieldDataType = "float64"
	FieldDataTypeInt64        FieldDataType = "int64"
	FieldDataTypeBool         FieldDataType = "bool"
	FieldDataTypeArrayString  FieldDataType = "[]string"
	FieldDataTypeArrayInt64   FieldDataType = "[]int64"
	FieldDataTypeArrayFloat64 FieldDataType = "[]float64"
	FieldDataTypeArrayBool    FieldDataType = "[]bool"
	FieldDataTypeArrayJSON    FieldDataType = "[]json"
	FieldDataTypeArrayDynamic FieldDataType = "[]dynamic"
)

func (t FieldDataType) String() string {
	return string(t)
}

func MakeKeyForRFCache(bucketTs int64, fingerprint string) string {
	var v strings.Builder
	v.WriteString(strconv.Itoa(int(bucketTs)))
	v.WriteString(":")
	v.WriteString(fingerprint)
	return v.String()
}

func MakeKeyForAttributeKeys(tagKey string, tagType TagType, dataType FieldDataType) string {
	var key strings.Builder
	key.WriteString(tagKey)
	key.WriteString(":")
	key.WriteString(string(tagType))
	key.WriteString(":")
	key.WriteString(string(dataType))
	return key.String()
}

func MakeKeyForSkipKeys(context TagType, tagKey string) string {
	var key strings.Builder
	key.WriteString(string(context))
	key.WriteString(":")
	key.WriteString(tagKey)
	return key.String()
}

// Unquote attempts to unquote the string if not then returns the original
func Unquote(value string) string {
	unquoted, err := strconv.Unquote(value)
	if err == nil {
		return unquoted
	}

	return value
}

// IsJSON works with encoding/json instead of goccy because of better benchmarking specifically for Valid function with default package
// read here: https://github.com/SigNoz/signoz-otel-collector/pull/641#issuecomment-3068629067
func IsJSON(v any) bool {
	switch val := v.(type) {
	case string:
		return encodingjson.Valid([]byte(val))
	case []byte:
		return encodingjson.Valid(val)
	}

	return false
}

func Concurrency() int {
	return int(math.Max(1, float64(runtime.GOMAXPROCS(0))))
}

func ToPointer[T any](v T) *T {
	return &v
}

func ToLookUpMap[T comparable](s []T) map[T]struct{} {
	lookUp := map[T]struct{}{}
	for _, e := range s {
		lookUp[e] = struct{}{}
	}
	return lookUp
}
