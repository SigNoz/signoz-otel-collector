package fieldvalues

import (
	"strconv"
	"strings"

	"go.opentelemetry.io/collector/pdata/pcommon"

	"github.com/SigNoz/signoz-otel-collector/constants"
)

// addAttrs adds the attributes of a scope, a record or a span event to the
// record of the walk, with the names and the types under which the exporter
// of the signal stores them. A reader asks for a field by the name and the
// data type of its key, so they must be the same here.
//
//   - flattenMaps is for the attributes of a span: the traces exporter
//     stores a map attribute as one attribute for each leaf, with a dotted
//     name. The logs exporter stores a map as one JSON string.
//   - skipInternal is for the attributes of a log record: an attribute with
//     the internal prefix, such as the original body and the log id, is not
//     a field of the user.
func (p *push) addAttrs(ctx fieldContext, m pcommon.Map, skipInternal bool, flattenMaps bool) {
	m.Range(func(k string, v pcommon.Value) bool {
		switch {
		case skipInternal && strings.HasPrefix(k, constants.SignozInternalAttrPrefix):
		case flattenMaps && v.Type() == pcommon.ValueTypeMap:
			p.addFlatAttrs(ctx, k, v)
		default:
			p.addAttr(ctx, k, v)
		}
		return true
	})
}

// addAttr gives an attribute the type under which its exporter stores it.
//
//   - Scope and event attributes are strings, whatever their type.
//   - The attributes of a log record or a span keep numbers and bools. An
//     int and a double are both float64: the exporters store the two in one
//     column of Float64. All other types are strings.
//   - A map, a slice and bytes have their key only. Their string is a text
//     and not a value to filter on.
func (p *push) addAttr(ctx fieldContext, name string, v pcommon.Value) {
	switch v.Type() {
	case pcommon.ValueTypeStr:
		p.addString(ctx, typeString, name, v.Str())
	case pcommon.ValueTypeInt, pcommon.ValueTypeDouble, pcommon.ValueTypeBool:
		switch {
		case ctx != contextAttribute:
			p.addString(ctx, typeString, name, v.AsString())
		case v.Type() == pcommon.ValueTypeBool:
			p.addBool(ctx, typeBool, name, v.Bool())
		case v.Type() == pcommon.ValueTypeInt:
			p.addNumber(ctx, typeFloat64, name, float64(v.Int()))
		default:
			p.addNumber(ctx, typeFloat64, name, v.Double())
		}
	default:
		p.addField(ctx, typeString, name)
	}
}

// addFlatAttrs adds the leaves of a map attribute of a span, as
// utils/flatten names them: a dot between the levels, and the index for the
// items of a slice.
func (p *push) addFlatAttrs(ctx fieldContext, name string, v pcommon.Value) {
	switch v.Type() {
	case pcommon.ValueTypeMap:
		v.Map().Range(func(k string, child pcommon.Value) bool {
			p.addFlatAttrs(ctx, name+"."+k, child)
			return true
		})
	case pcommon.ValueTypeSlice:
		items := v.Slice()
		for i := 0; i < items.Len(); i++ {
			p.addFlatAttrs(ctx, name+"."+strconv.Itoa(i), items.At(i))
		}
	default:
		p.addAttr(ctx, name, v)
	}
}
