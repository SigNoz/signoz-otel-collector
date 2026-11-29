package fieldvalues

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
	}
	return ""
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

// fieldKey is one row of field_keys_v2.
type fieldKey struct {
	ctx      fieldContext
	dataType dataType
	name     string
}
