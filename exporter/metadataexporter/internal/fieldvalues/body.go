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

// addBody adds the fields of a JSON log body to the record of the walk: one
// field for each path, named by its dotted path. The walk follows the JSON
// writer, so that the keys and their data types are the same as in
// signoz_metadata.field_keys:
//
//   - An array has one key, with the type of the array. Each of its
//     elements that is not an object is a value of that key.
//   - The message field is a string key, with no value and no keys below
//     it.
//   - Keys that look like ids, maps with too many keys, long arrays, nested
//     arrays and paths below the depth limit have no key.
func (p *push) addBody(body pcommon.Value) {
	if body.Type() != pcommon.ValueTypeMap {
		return
	}
	p.walkBody("", body, 0)
}

func (p *push) walkBody(prefix string, val pcommon.Value, level int) {
	limits := p.w.bodyJSON
	if prefix == bodyMessageField {
		p.addField(contextBody, typeString, prefix)
		return
	}
	if strings.HasPrefix(prefix, bodyMessageField+".") {
		return
	}
	if level > limits.MaxDepthTraverse && (val.Type() == pcommon.ValueTypeMap || val.Type() == pcommon.ValueTypeSlice) {
		return
	}
	switch val.Type() {
	case pcommon.ValueTypeMap:
		m := val.Map()
		if m.Len() > limits.MaxKeysAtLevel {
			return
		}
		m.Range(func(key string, child pcommon.Value) bool {
			if keycheck.IsCardinal(key) {
				return true
			}
			path := key
			if prefix != "" {
				path = prefix + "." + key
			}
			p.walkBody(path, child, level+2)
			return true
		})
	case pcommon.ValueTypeSlice:
		s := val.Slice()
		if s.Len() == 0 || s.Len() > limits.MaxArrayElementsAllowed {
			return
		}
		// A nested array ends the walk of the array with no key. The objects
		// before it are walked, as in the JSON writer.
		var objects, strs, floats, ints, bools bool
		for i := 0; i < s.Len(); i++ {
			el := s.At(i)
			switch el.Type() {
			case pcommon.ValueTypeMap:
				p.bodyArrays++
				p.walkBody(prefix+bodyArraySuffix, el, level)
				p.bodyArrays--
				objects = true
			case pcommon.ValueTypeSlice:
				return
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
			return
		}
		if !primitives {
			p.addField(contextBody, array, prefix)
			return
		}
		for i := 0; i < s.Len(); i++ {
			p.addBodyValue(prefix, s.At(i), array)
		}
	default:
		p.addBodyValue(prefix, val, 0)
	}
}

// addBodyValue adds one value of a path. array is the type of the array
// that the value is an element of, or 0.
func (p *push) addBodyValue(path string, val pcommon.Value, array dataType) {
	dataType, added := array, len(p.pairs)
	switch val.Type() {
	case pcommon.ValueTypeStr:
		if array == 0 {
			dataType = typeString
		}
		p.addString(contextBody, dataType, path, val.Str())
	case pcommon.ValueTypeInt:
		if array == 0 {
			dataType = typeInt64
		}
		p.addNumber(contextBody, dataType, path, float64(val.Int()))
	case pcommon.ValueTypeDouble:
		if array == 0 {
			dataType = typeFloat64
		}
		p.addNumber(contextBody, dataType, path, val.Double())
	case pcommon.ValueTypeBool:
		if array == 0 {
			dataType = typeBool
		}
		p.addBool(contextBody, dataType, path, val.Bool())
	case pcommon.ValueTypeBytes:
		if array == 0 {
			dataType = typeString
		}
		p.addField(contextBody, dataType, path)
	}
	if (array != 0 || p.bodyArrays > 0) && len(p.pairs) > added {
		p.pairs[added].repeats = true
	}
}

// BodyKeys lists the keys that the walk of a JSON body finds, as "path type".
// The metadata exporter uses it to check the walk against its JSON writer.
func BodyKeys(body pcommon.Value, limits BodyJSONLimits) []string {
	p := &push{w: &Writer{bodyJSON: &limits}}
	p.addBody(body)
	var out []string
	for _, k := range p.keys {
		out = append(out, k.key.name+" "+k.key.dataType.String())
	}
	return out
}
