package pdatajson

import (
	"encoding/base64"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"go.opentelemetry.io/collector/pdata/pcommon"
)

const maxPooledBufferSize = 64 << 10

var bufferPool = sync.Pool{New: func() any { return new([]byte) }}

func getBuffer() *[]byte {
	b := bufferPool.Get().(*[]byte)
	*b = (*b)[:0]
	return b
}

func putBuffer(b *[]byte) {
	if cap(*b) > maxPooledBufferSize {
		return
	}
	bufferPool.Put(b)
}

type Encoder struct {
	SkipTopLevelKeyPrefixes []string
}

func (e Encoder) AppendValue(dst []byte, v pcommon.Value) []byte {
	if v.Type() == pcommon.ValueTypeMap {
		return e.AppendMap(dst, v.Map())
	}
	return appendValue(dst, v)
}

func (e Encoder) AppendMap(dst []byte, m pcommon.Map) []byte {
	return appendMap(dst, m, e.SkipTopLevelKeyPrefixes)
}

func (e Encoder) MarshalMap(m pcommon.Map) string {
	if m.Len() == 0 {
		return "{}"
	}
	b := getBuffer()
	defer putBuffer(b)
	*b = e.AppendMap(*b, m)
	return string(*b)
}

func (e Encoder) MarshalPaths(m pcommon.Map, paths map[string]struct{}) string {
	if m.Len() == 0 || len(paths) == 0 {
		return "{}"
	}
	b := getBuffer()
	defer putBuffer(b)
	*b = append(*b, '{')
	first := true
	for path := range paths {
		v, ok := pathValue(m, path, e.SkipTopLevelKeyPrefixes)
		if !ok {
			continue
		}
		if !first {
			*b = append(*b, ',')
		}
		first = false
		*b = appendString(*b, path)
		*b = append(*b, ':')
		*b = appendValue(*b, v)
	}
	*b = append(*b, '}')
	return string(*b)
}

func pathValue(m pcommon.Map, path string, skipKeyPrefixes []string) (pcommon.Value, bool) {
	if v, ok := m.Get(path); ok && v.Type() != pcommon.ValueTypeMap && !hasAnyPrefix(path, skipKeyPrefixes) {
		return v, true
	}
	head, tail, ok := strings.Cut(path, ".")
	if !ok || hasAnyPrefix(head, skipKeyPrefixes) {
		return pcommon.Value{}, false
	}
	if nested, ok := m.Get(head); ok && nested.Type() == pcommon.ValueTypeMap {
		return pathValue(nested.Map(), tail, nil)
	}
	return pcommon.Value{}, false
}

func appendValue(dst []byte, v pcommon.Value) []byte {
	switch v.Type() {
	case pcommon.ValueTypeStr:
		return appendString(dst, v.Str())
	case pcommon.ValueTypeInt:
		return strconv.AppendInt(dst, v.Int(), 10)
	case pcommon.ValueTypeDouble:
		return appendFloat(dst, v.Double())
	case pcommon.ValueTypeBool:
		return strconv.AppendBool(dst, v.Bool())
	case pcommon.ValueTypeBytes:
		dst = append(dst, '"')
		dst = base64.StdEncoding.AppendEncode(dst, v.Bytes().AsRaw())
		return append(dst, '"')
	case pcommon.ValueTypeMap:
		return appendMap(dst, v.Map(), nil)
	case pcommon.ValueTypeSlice:
		s := v.Slice()
		dst = append(dst, '[')
		for i := 0; i < s.Len(); i++ {
			if i > 0 {
				dst = append(dst, ',')
			}
			dst = appendValue(dst, s.At(i))
		}
		return append(dst, ']')
	default:
		return append(dst, "null"...)
	}
}

func appendMap(dst []byte, m pcommon.Map, skipKeyPrefixes []string) []byte {
	dst = append(dst, '{')
	first := true
	for k, v := range m.All() {
		if hasAnyPrefix(k, skipKeyPrefixes) {
			continue
		}
		if !first {
			dst = append(dst, ',')
		}
		first = false
		dst = appendString(dst, k)
		dst = append(dst, ':')
		dst = appendValue(dst, v)
	}
	return append(dst, '}')
}

func hasAnyPrefix(k string, prefixes []string) bool {
	for _, prefix := range prefixes {
		if strings.HasPrefix(k, prefix) {
			return true
		}
	}
	return false
}

func appendFloat(dst []byte, f float64) []byte {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return append(dst, "null"...)
	}
	start := len(dst)
	dst = strconv.AppendFloat(dst, f, 'g', -1, 64)
	num := dst[start:]
	if slices.Contains(num, '.') {
		return dst
	}
	exp := slices.Index(num, 'e')
	if exp < 0 {
		return append(dst, ".0"...)
	}
	dst = append(dst, ".0"...)
	exp += start
	copy(dst[exp+2:], dst[exp:])
	dst[exp], dst[exp+1] = '.', '0'
	return dst
}

const hexDigits = "0123456789abcdef"

func appendString(dst []byte, s string) []byte {
	dst = append(dst, '"')
	start := 0
	for i := 0; i < len(s); {
		if b := s[i]; b < utf8.RuneSelf {
			if b >= 0x20 && b != '"' && b != '\\' && b != '<' && b != '>' && b != '&' {
				i++
				continue
			}
			dst = append(dst, s[start:i]...)
			switch b {
			case '"', '\\':
				dst = append(dst, '\\', b)
			case '\n':
				dst = append(dst, '\\', 'n')
			case '\r':
				dst = append(dst, '\\', 'r')
			case '\t':
				dst = append(dst, '\\', 't')
			default:
				dst = append(dst, '\\', 'u', '0', '0', hexDigits[b>>4], hexDigits[b&0xF])
			}
			i++
			start = i
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 {
			dst = append(dst, s[start:i]...)
			dst = append(dst, '\\', 'u', 'f', 'f', 'f', 'd')
			i += size
			start = i
			continue
		}
		if r == 0x2028 || r == 0x2029 {
			dst = append(dst, s[start:i]...)
			dst = append(dst, '\\', 'u', '2', '0', '2', hexDigits[r&0xF])
			i += size
			start = i
			continue
		}
		i += size
	}
	dst = append(dst, s[start:]...)
	return append(dst, '"')
}
