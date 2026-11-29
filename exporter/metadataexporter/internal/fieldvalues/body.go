package fieldvalues

import (
	"strings"

	"go.opentelemetry.io/collector/pdata/pcommon"

	"github.com/SigNoz/signoz-otel-collector/pkg/keycheck"
)

// BodyJSONLimits are the limits of the walk over a JSON log body. They are
// the limits of the JSON writer of the metadata exporter, so both see the
// same paths.
type BodyJSONLimits struct {
	MaxDepthTraverse        int
	MaxArrayElementsAllowed int
	MaxKeysAtLevel          int
}

const (
	bodyArraySuffix  = "[]"
	bodyMessageField = "message"
)

// appendBodyKeys lists the keys of a JSON log body: one key for each path,
// named by its dotted path. The walk follows the JSON writer, so that the
// keys and their data types are the same as in signoz_metadata.field_keys:
//
//   - An array has one key, with the type of the array.
//   - The message field is a string key, with no keys below it.
//   - Keys that look like ids, maps with too many keys, long arrays, nested
//     arrays and paths below the depth limit have no key.
func appendBodyKeys(dst []fieldKey, body pcommon.Value, limits BodyJSONLimits) []fieldKey {
	if body.Type() != pcommon.ValueTypeMap {
		return dst
	}
	return walkBody(dst, "", body, 0, limits)
}

func walkBody(dst []fieldKey, prefix string, val pcommon.Value, level int, limits BodyJSONLimits) []fieldKey {
	if prefix == bodyMessageField {
		return append(dst, fieldKey{ctx: contextBody, dataType: typeString, name: prefix})
	}
	if strings.HasPrefix(prefix, bodyMessageField+".") {
		return dst
	}
	if level > limits.MaxDepthTraverse && (val.Type() == pcommon.ValueTypeMap || val.Type() == pcommon.ValueTypeSlice) {
		return dst
	}
	switch val.Type() {
	case pcommon.ValueTypeMap:
		m := val.Map()
		if m.Len() > limits.MaxKeysAtLevel {
			return dst
		}
		m.Range(func(key string, child pcommon.Value) bool {
			if keycheck.IsCardinal(key) {
				return true
			}
			path := key
			if prefix != "" {
				path = prefix + "." + key
			}
			dst = walkBody(dst, path, child, level+2, limits)
			return true
		})
		return dst
	case pcommon.ValueTypeSlice:
		s := val.Slice()
		if s.Len() == 0 || s.Len() > limits.MaxArrayElementsAllowed {
			return dst
		}
		// A nested array ends the walk of the array with no key. The objects
		// before it are walked, as in the JSON writer.
		var objects, strs, floats, ints, bools bool
		for i := 0; i < s.Len(); i++ {
			el := s.At(i)
			switch el.Type() {
			case pcommon.ValueTypeMap:
				dst = walkBody(dst, prefix+bodyArraySuffix, el, level, limits)
				objects = true
			case pcommon.ValueTypeSlice:
				return dst
			case pcommon.ValueTypeStr, pcommon.ValueTypeBytes:
				strs = true
			case pcommon.ValueTypeDouble:
				floats = true
			case pcommon.ValueTypeInt:
				ints = true
			case pcommon.ValueTypeBool:
				bools = true
			}
		}
		primitives := strs || floats || ints || bools
		var array dataType
		switch {
		case objects && primitives:
			array = typeArrayDynamic
		case objects:
			array = typeArrayJSON
		case strs && (floats || ints || bools):
			array = typeArrayDynamic
		case strs:
			array = typeArrayString
		case floats:
			array = typeArrayFloat64
		case ints:
			array = typeArrayInt64
		case bools:
			array = typeArrayBool
		default:
			return dst
		}
		return append(dst, fieldKey{ctx: contextBody, dataType: array, name: prefix})
	case pcommon.ValueTypeStr, pcommon.ValueTypeBytes:
		return append(dst, fieldKey{ctx: contextBody, dataType: typeString, name: prefix})
	case pcommon.ValueTypeInt:
		return append(dst, fieldKey{ctx: contextBody, dataType: typeInt64, name: prefix})
	case pcommon.ValueTypeDouble:
		return append(dst, fieldKey{ctx: contextBody, dataType: typeFloat64, name: prefix})
	case pcommon.ValueTypeBool:
		return append(dst, fieldKey{ctx: contextBody, dataType: typeBool, name: prefix})
	}
	return dst
}

// BodyKeys lists the keys that the walk of a JSON body finds, as "path type".
// A key that the walk finds more than once is listed more than once. The
// metadata exporter uses it to check the walk against its JSON writer.
func BodyKeys(body pcommon.Value, limits BodyJSONLimits) []string {
	var out []string
	for _, k := range appendBodyKeys(nil, body, limits) {
		out = append(out, k.name+" "+k.dataType.String())
	}
	return out
}
