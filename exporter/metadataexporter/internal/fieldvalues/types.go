package fieldvalues

import (
	"github.com/cespare/xxhash/v2"
	"go.opentelemetry.io/collector/pdata/pcommon"
)

// fieldContext is the part of a record that holds a field.
type fieldContext uint8

const (
	contextResource  fieldContext = 1
	contextAttribute fieldContext = 2
	contextScope     fieldContext = 3
	contextSpan      fieldContext = 4
	contextLog       fieldContext = 5
	contextEvent     fieldContext = 6
	contextBody      fieldContext = 7
	// contextMetric is the context of the row that says that a resource has
	// a metric. No key has it.
	contextMetric fieldContext = 8
)

func (c fieldContext) String() string {
	switch c {
	case contextResource:
		return "resource"
	case contextAttribute:
		return "attribute"
	case contextScope:
		return "scope"
	case contextSpan:
		return "span"
	case contextLog:
		return "log"
	case contextEvent:
		return "event"
	case contextBody:
		return "body"
	case contextMetric:
		return "metric"
	}
	return ""
}

func parseFieldContext(s string) (fieldContext, bool) {
	for c := contextResource; c <= contextMetric; c++ {
		if c.String() == s {
			return c, true
		}
	}
	return 0, false
}

// dataType is the data type of a field key: the type with which the exporter
// of the signal stores the field. The array types are those of the paths of
// JSON bodies, as the JSON writer names them.
type dataType uint8

const (
	typeString       dataType = 1
	typeBool         dataType = 2
	typeInt64        dataType = 3
	typeFloat64      dataType = 4
	typeArrayString  dataType = 5
	typeArrayInt64   dataType = 6
	typeArrayFloat64 dataType = 7
	typeArrayBool    dataType = 8
	typeArrayJSON    dataType = 9
	typeArrayDynamic dataType = 10
)

func (d dataType) String() string {
	switch d {
	case typeString:
		return "string"
	case typeBool:
		return "bool"
	case typeInt64:
		return "int64"
	case typeFloat64:
		return "float64"
	case typeArrayString:
		return "[]string"
	case typeArrayInt64:
		return "[]int64"
	case typeArrayFloat64:
		return "[]float64"
	case typeArrayBool:
		return "[]bool"
	case typeArrayJSON:
		return "[]json"
	case typeArrayDynamic:
		return "[]dynamic"
	}
	return ""
}

func parseDataType(s string) (dataType, bool) {
	for d := typeString; d <= typeArrayDynamic; d++ {
		if d.String() == s {
			return d, true
		}
	}
	return 0, false
}

type fieldKey struct {
	ctx      fieldContext
	dataType dataType
	name     string
	// metric and suffix give the name of the metric of a label: the name
	// of the series as the metrics exporter stores it, such as
	// http.server.duration and .bucket. They are joined only for an insert.
	// Both are empty for logs and traces.
	metric, suffix string
}

func (k fieldKey) metricName() string {
	return k.metric + k.suffix
}

// id gives the hash of the key. It is never 0, which marks an empty place
// of a table of ids.
func (k fieldKey) id() uint64 {
	return keyID(labelHash(k.ctx, k.dataType, xxhash.Sum64String(k.name)), metricHash(k.metric, k.suffix))
}

// labelHash is the part of the id of a key without its metric. name is the
// hash of the name of the key.
func labelHash(ctx fieldContext, dataType dataType, name uint64) uint64 {
	return name ^ uint64(ctx)<<8 ^ uint64(dataType)
}

// metricHash is the hash of the name of a metric, and 0 for no metric. It
// does not join the two parts of the name.
func metricHash(metric, suffix string) uint64 {
	if metric == "" {
		return 0
	}
	var d xxhash.Digest
	d.Reset()
	_, _ = d.WriteString(metric)
	_, _ = d.WriteString(suffix)
	return mix64(d.Sum64()) | 1
}

func keyID(label, metric uint64) uint64 {
	return mix64(label^metric) | 1<<63
}

// mix64 is the splitmix64 finalizer. It spreads the bits of its input, so
// that the low bits of the result can pick a place of a table.
func mix64(x uint64) uint64 {
	x ^= x >> 30
	x *= 0xbf58476d1ce4e5b9
	x ^= x >> 27
	x *= 0x94d049bb133111eb
	x ^= x >> 31
	return x
}

// pair is one field of a record, with its value.
type pair struct {
	key fieldKey
	id  uint64
	// str is the value of a string or a bool field, and num the value of a
	// number field.
	str string
	num float64
	// number is the value of a label of a metric that is a number. The
	// metrics exporter stores it as a string.
	number pcommon.Value
	// value is the hash of the value, and hash that of the key and the
	// value.
	value, hash uint64
	// field counts the values of the field. It is nil for a field with no
	// value that is stored, and for a field that is not counted: such a
	// field has its key only.
	field *recordField
	// in says whether the pair is in the hash of the set of its record.
	in bool
}

// row is one row of field_values_sets.
type row struct {
	key fieldKey
	str string
	num float64
	// resourceHash is the id of the resource of the row. attrsHash is the
	// id of its set, and 0 for a row of the resource itself.
	resourceHash, attrsHash uint64
	// inHash says whether the field is in the id of the resource, or in the
	// hash of the set.
	inHash bool
	// seen is the time of the row in Unix milliseconds: the time of the
	// push, or the start of the next window for a row that is written ahead.
	seen int64
}
