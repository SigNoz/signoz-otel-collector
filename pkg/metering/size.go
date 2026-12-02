package metering

import (
	"math"
	"strconv"
	"unicode/utf8"

	"go.opentelemetry.io/collector/pdata/pcommon"
)

// The functions in this file return the number of bytes of the JSON text of a
// pdata value without building the text. The size must be the same as the
// length of the text, byte for byte, because the size is billed. Each function
// returns false for a value that it does not cover, and the caller then
// encodes the value.

// maxSizedMapKeys is the largest map that the functions size. The keys of a
// pdata map can repeat and the JSON text has each key one time, so each key is
// compared with the keys before it.
const maxSizedMapKeys = 64

// maxSizedDepth keeps the walk far from the depth where utils.SanitizeJSON
// replaces a nested value with its text.
const maxSizedDepth = 32

// SizeOfValueAsString returns len(v.AsString()).
func SizeOfValueAsString(v pcommon.Value) int {
	switch v.Type() {
	case pcommon.ValueTypeEmpty:
		return 0
	case pcommon.ValueTypeStr:
		return len(v.Str())
	case pcommon.ValueTypeMap, pcommon.ValueTypeSlice:
		// AsString encodes with encoding/json, HTML characters not escaped.
		// A float that is not finite fails that encode, so it is not sized.
		if size, ok := sizeOfJSONValue(v, false, false, 0); ok {
			return size
		}
	}
	return len(v.AsString())
}

// sizeOfJSONValue returns the size of the JSON text of v.AsRaw().
// With goccy, the text is that of json.Marshal of goccy/go-json, which escapes
// HTML characters. Without it, the text is that of an encoding/json encoder
// with SetEscapeHTML(false), which pdata uses for AsString.
// sanitized is the form after utils.SanitizeJSON.
func sizeOfJSONValue(v pcommon.Value, goccy, sanitized bool, depth int) (int, bool) {
	switch v.Type() {
	case pcommon.ValueTypeEmpty:
		return len("null"), true
	case pcommon.ValueTypeStr:
		return sizeOfJSONString(v.Str(), goccy)
	case pcommon.ValueTypeBool:
		if v.Bool() {
			return len("true"), true
		}
		return len("false"), true
	case pcommon.ValueTypeInt:
		return sizeOfInt64(v.Int()), true
	case pcommon.ValueTypeDouble:
		return sizeOfJSONFloat(v.Double(), goccy, sanitized)
	case pcommon.ValueTypeBytes:
		// AsRaw gives nil for no bytes, and nil is null in JSON. Other byte
		// slices are a base64 string with padding.
		if v.Bytes().Len() == 0 {
			return len("null"), true
		}
		return 2 + (v.Bytes().Len()+2)/3*4, true
	case pcommon.ValueTypeMap:
		return sizeOfJSONMap(v.Map(), goccy, sanitized, depth, nil)
	case pcommon.ValueTypeSlice:
		if depth >= maxSizedDepth {
			return 0, false
		}
		s := v.Slice()
		size := 2
		for i := 0; i < s.Len(); i++ {
			n, ok := sizeOfJSONValue(s.At(i), goccy, sanitized, depth+1)
			if !ok {
				return 0, false
			}
			size += n + 1
		}
		if s.Len() > 0 {
			size--
		}
		return size, true
	}
	return 0, false
}

// sizeOfJSONMap returns the size of the JSON object of m.AsRaw() without the
// keys for which skip returns true.
func sizeOfJSONMap(m pcommon.Map, goccy, sanitized bool, depth int, skip func(string) bool) (int, bool) {
	if depth >= maxSizedDepth || m.Len() > maxSizedMapKeys {
		return 0, false
	}
	var (
		keys  [maxSizedMapKeys]string
		count int
		size  = 2
		ok    = true
	)
	m.Range(func(k string, v pcommon.Value) bool {
		for i := 0; i < count; i++ {
			if keys[i] == k {
				ok = false
				return false
			}
		}
		keys[count] = k
		count++
		if skip != nil && skip(k) {
			return true
		}
		keySize, sized := sizeOfJSONString(k, goccy)
		if !sized {
			ok = false
			return false
		}
		n, sized := sizeOfJSONValue(v, goccy, sanitized, depth+1)
		if !sized {
			ok = false
			return false
		}
		size += keySize + 1 + n + 1
		return true
	})
	if !ok {
		return 0, false
	}
	if size > 2 {
		size--
	}
	return size, true
}

// sizeOfJSONFloat is the size of a float64 in JSON: the shortest decimal form,
// with an exponent below 1e-6 and from 1e21. encoding/json writes e-9 for
// e-09; goccy/go-json keeps e-09.
func sizeOfJSONFloat(f float64, goccy, sanitized bool) (int, bool) {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		if sanitized {
			return len("null"), true
		}
		return 0, false
	}
	// utils.SanitizeJSON writes these in another form.
	if sanitized && (f >= 1<<63 || f <= -(1<<63)) {
		return 0, false
	}
	var scratch [64]byte
	abs := math.Abs(f)
	format := byte('f')
	if abs != 0 && (abs < 1e-6 || abs >= 1e21) {
		format = 'e'
	}
	b := strconv.AppendFloat(scratch[:0], f, format, -1, 64)
	n := len(b)
	if !goccy && format == 'e' && n >= 4 && b[n-4] == 'e' && b[n-3] == '-' && b[n-2] == '0' {
		n--
	}
	return n, true
}

func sizeOfInt64(i int64) int {
	var scratch [20]byte
	return len(strconv.AppendInt(scratch[:0], i, 10))
}

// sizeOfJSONString is the size of s as a JSON string with its quotes.
// It covers the strings that each JSON encoder writes in one known form:
// printable ASCII, new line, carriage return, tab, and valid UTF-8. The other
// control characters, U+2028, U+2029 and bytes that are not UTF-8 are written
// in forms that changed between versions of the encoders, so they are not
// covered.
func sizeOfJSONString(s string, goccy bool) (int, bool) {
	size := 2
	for i := 0; i < len(s); {
		b := s[i]
		if b < utf8.RuneSelf {
			i++
			switch {
			case b == '"' || b == '\\' || b == '\n' || b == '\r' || b == '\t':
				size += 2
			case b < 0x20 || b == 0x7f:
				return 0, false
			case goccy && (b == '<' || b == '>' || b == '&'):
				size += 6
			default:
				size++
			}
			continue
		}
		r, n := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError || r == '\u2028' || r == '\u2029' {
			return 0, false
		}
		i += n
		size += n
	}
	return size, true
}

// sizeOfFlatNumberStringBool returns the sizes of the three JSON objects that
// hold the number, string and bool values of m, without the keys for which
// skip returns true. It covers a map of strings, numbers and bools.
func sizeOfFlatNumberStringBool(m pcommon.Map, skip func(string) bool) (numbers, strings, bools int, ok bool) {
	if m.Len() > maxSizedMapKeys {
		return 0, 0, 0, false
	}
	var (
		keys  [maxSizedMapKeys]string
		count int
	)
	numbers, strings, bools, ok = 2, 2, 2, true
	m.Range(func(k string, v pcommon.Value) bool {
		for i := 0; i < count; i++ {
			if keys[i] == k {
				ok = false
				return false
			}
		}
		keys[count] = k
		count++
		if skip(k) {
			return true
		}
		keySize, sized := sizeOfJSONString(k, true)
		if !sized {
			ok = false
			return false
		}
		switch v.Type() {
		case pcommon.ValueTypeDouble:
			if math.IsNaN(v.Double()) || math.IsInf(v.Double(), 0) {
				return true
			}
			n, _ := sizeOfJSONFloat(v.Double(), true, false)
			numbers += keySize + 1 + n + 1
		case pcommon.ValueTypeInt:
			n, _ := sizeOfJSONFloat(float64(v.Int()), true, false)
			numbers += keySize + 1 + n + 1
		case pcommon.ValueTypeBool:
			bools += keySize + 1 + len("true") + 1
			if !v.Bool() {
				bools++
			}
		case pcommon.ValueTypeStr:
			n, sized := sizeOfJSONString(v.Str(), true)
			if !sized {
				ok = false
				return false
			}
			strings += keySize + 1 + n + 1
		default:
			ok = false
			return false
		}
		return true
	})
	if !ok {
		return 0, 0, 0, false
	}
	if numbers > 2 {
		numbers--
	}
	if strings > 2 {
		strings--
	}
	if bools > 2 {
		bools--
	}
	return numbers, strings, bools, true
}
