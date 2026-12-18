package fieldvalues

import (
	"strconv"
	"strings"
	"sync"

	"go.opentelemetry.io/collector/pdata/pcommon"

	"github.com/SigNoz/signoz-otel-collector/constants"
)

// maxPooledKeys keeps the list of a large push out of the pool, so that a
// large push does not hold its memory after it is done.
const maxPooledKeys = 1 << 16

// The keys of a push are listed from the pdata before the writer lock is
// taken. Under the lock, only the check of each key is left.
var keysPool = sync.Pool{New: func() any { return new([]fieldKey) }}

func putKeys(keys *[]fieldKey) {
	if cap(*keys) > maxPooledKeys {
		return
	}
	clear(*keys)
	*keys = (*keys)[:0]
	keysPool.Put(keys)
}

// appendAttrKeys lists the keys of attributes, with the names and the types
// under which the exporter of the signal stores them. A reader asks for a
// field by the name and the data type of its key, so they must be the same
// here.
//
//   - Resource, scope and event attributes are strings, whatever their type.
//   - The attributes of a log record or a span keep numbers and bools. All
//     other types are strings.
//   - flattenMaps is for the resource and the attributes of a span: the
//     traces exporter stores a map attribute as one attribute for each leaf,
//     with a dotted name. The leaves of a resource map are strings. The logs
//     exporter stores a map as one JSON string.
//   - skipInternal is for the attributes of a log record: an attribute with
//     the internal prefix, such as the original body and the log id, is not
//     a field of the user.
func appendAttrKeys(dst []fieldKey, ctx fieldContext, m pcommon.Map, skipInternal bool, flattenMaps bool) []fieldKey {
	m.Range(func(k string, v pcommon.Value) bool {
		switch {
		case skipInternal && strings.HasPrefix(k, constants.SignozInternalAttrPrefix):
		case flattenMaps && ctx == contextResource && v.Type() == pcommon.ValueTypeMap:
			dst = appendFlatKeys(dst, ctx, k, v)
		case ctx != contextAttribute:
			dst = append(dst, fieldKey{ctx: ctx, dataType: typeString, name: k})
		case flattenMaps && v.Type() == pcommon.ValueTypeMap:
			dst = appendFlatKeys(dst, ctx, k, v)
		default:
			dst = append(dst, fieldKey{ctx: ctx, dataType: attrDataType(v), name: k})
		}
		return true
	})
	return dst
}

// attrDataType gives float64 for an int: the exporters store the two in one
// column of Float64.
func attrDataType(v pcommon.Value) dataType {
	switch v.Type() {
	case pcommon.ValueTypeInt, pcommon.ValueTypeDouble:
		return typeFloat64
	case pcommon.ValueTypeBool:
		return typeBool
	}
	return typeString
}

// appendFlatKeys gives the leaves of a map attribute of a span or of its
// resource, as utils/flatten names them: a dot between the levels, and the
// index for the items of a slice.
func appendFlatKeys(dst []fieldKey, ctx fieldContext, name string, v pcommon.Value) []fieldKey {
	switch v.Type() {
	case pcommon.ValueTypeMap:
		v.Map().Range(func(k string, child pcommon.Value) bool {
			dst = appendFlatKeys(dst, ctx, name+"."+k, child)
			return true
		})
		return dst
	case pcommon.ValueTypeSlice:
		items := v.Slice()
		for i := 0; i < items.Len(); i++ {
			dst = appendFlatKeys(dst, ctx, name+"."+strconv.Itoa(i), items.At(i))
		}
		return dst
	}
	leafType := typeString
	if ctx == contextAttribute {
		leafType = attrDataType(v)
	}
	return append(dst, fieldKey{ctx: ctx, dataType: leafType, name: name})
}
