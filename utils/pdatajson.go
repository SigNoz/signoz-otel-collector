package utils

import (
	"cmp"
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

type jsonEntry struct {
	key   string
	value pcommon.Value
}

type jsonEncoder struct {
	buf     []byte
	entries []jsonEntry
}

var jsonEncoderPool = sync.Pool{New: func() any { return &jsonEncoder{} }}

func getJSONEncoder() *jsonEncoder {
	e := jsonEncoderPool.Get().(*jsonEncoder)
	e.buf = e.buf[:0]
	e.entries = e.entries[:0]
	return e
}

func putJSONEncoder(e *jsonEncoder) {
	if cap(e.buf) > maxPooledBufferSize {
		return
	}
	clear(e.entries[:cap(e.entries)])
	jsonEncoderPool.Put(e)
}

func MapJSON(m pcommon.Map, excludeKeys ...string) string {
	if m.Len() == 0 {
		return "{}"
	}
	e := getJSONEncoder()
	defer putJSONEncoder(e)
	e.appendMap(m, 0, true, excludeKeys)
	if len(e.buf) == 2 {
		return "{}"
	}
	return string(e.buf)
}

func PromotedPathsJSON(m pcommon.Map, promotedPaths map[string]struct{}) string {
	if m.Len() == 0 || len(promotedPaths) == 0 {
		return "{}"
	}
	e := getJSONEncoder()
	defer putJSONEncoder(e)
	type found struct {
		path  string
		value pcommon.Value
		depth int
	}
	var hits []found
	for path := range promotedPaths {
		if v, depth, ok := promotedPathValue(m, path, 1); ok {
			hits = append(hits, found{path: path, value: v, depth: depth})
		}
	}
	if len(hits) == 0 {
		return "{}"
	}
	slices.SortFunc(hits, func(a, b found) int { return strings.Compare(a.path, b.path) })
	e.buf = append(e.buf, '{')
	for i, h := range hits {
		if i > 0 {
			e.buf = append(e.buf, ',')
		}
		e.buf = appendJSONString(e.buf, h.path)
		e.buf = append(e.buf, ':')
		e.appendValue(h.value, h.depth, 0, true)
	}
	e.buf = append(e.buf, '}')
	return string(e.buf)
}

func promotedPathValue(m pcommon.Map, path string, depth int) (pcommon.Value, int, bool) {
	if v, ok := lastValue(m, path); ok && v.Type() != pcommon.ValueTypeMap {
		return v, depth, true
	}
	head, tail, ok := strings.Cut(path, ".")
	if !ok {
		return pcommon.Value{}, 0, false
	}
	if nested, ok := lastValue(m, head); ok && nested.Type() == pcommon.ValueTypeMap {
		return promotedPathValue(nested.Map(), tail, depth+1)
	}
	return pcommon.Value{}, 0, false
}

func lastValue(m pcommon.Map, key string) (pcommon.Value, bool) {
	last, found := m.Get(key)
	if !found {
		return last, false
	}
	m.Range(func(k string, v pcommon.Value) bool {
		if k == key {
			last, found = v, true
		}
		return true
	})
	return last, found
}

func (e *jsonEncoder) appendValue(v pcommon.Value, depth, arrayDepth int, limitDepth bool) {
	switch v.Type() {
	case pcommon.ValueTypeStr:
		e.buf = appendJSONString(e.buf, v.Str())
	case pcommon.ValueTypeInt:
		e.buf = strconv.AppendInt(e.buf, v.Int(), 10)
	case pcommon.ValueTypeDouble:
		e.buf = appendJSONFloat(e.buf, v.Double())
	case pcommon.ValueTypeBool:
		e.buf = strconv.AppendBool(e.buf, v.Bool())
	case pcommon.ValueTypeBytes:
		e.buf = append(e.buf, '"')
		e.buf = base64.StdEncoding.AppendEncode(e.buf, v.Bytes().AsRaw())
		e.buf = append(e.buf, '"')
	case pcommon.ValueTypeMap:
		if limitDepth && depth >= maxJSONDepth {
			e.appendAsJSONText(v)
			return
		}
		e.appendMap(v.Map(), depth, limitDepth, nil)
	case pcommon.ValueTypeSlice:
		if limitDepth && (depth >= maxJSONDepth || arrayDepth >= maxJSONArrayDepth) {
			e.appendAsJSONText(v)
			return
		}
		s := v.Slice()
		e.buf = append(e.buf, '[')
		for i := 0; i < s.Len(); i++ {
			if i > 0 {
				e.buf = append(e.buf, ',')
			}
			e.appendValue(s.At(i), depth+1, arrayDepth+1, limitDepth)
		}
		e.buf = append(e.buf, ']')
	default:
		e.buf = append(e.buf, "null"...)
	}
}

func (e *jsonEncoder) appendMap(m pcommon.Map, depth int, limitDepth bool, excludeKeys []string) {
	start := len(e.entries)
	m.Range(func(k string, v pcommon.Value) bool {
		if !slices.Contains(excludeKeys, k) {
			e.entries = append(e.entries, jsonEntry{key: k, value: v})
		}
		return true
	})
	end := len(e.entries)
	slices.SortStableFunc(e.entries[start:end], func(a, b jsonEntry) int { return cmp.Compare(a.key, b.key) })

	e.buf = append(e.buf, '{')
	first := true
	for i := start; i < end; i++ {
		if i+1 < end && e.entries[i+1].key == e.entries[i].key {
			continue
		}
		if !first {
			e.buf = append(e.buf, ',')
		}
		first = false
		entry := e.entries[i]
		e.buf = appendJSONString(e.buf, entry.key)
		e.buf = append(e.buf, ':')
		e.appendValue(entry.value, depth+1, 0, limitDepth)
	}
	e.buf = append(e.buf, '}')
	clear(e.entries[start:end])
	e.entries = e.entries[:start]
}

func (e *jsonEncoder) appendAsJSONText(v pcommon.Value) {
	sub := getJSONEncoder()
	defer putJSONEncoder(sub)
	sub.appendValue(v, 0, 0, false)
	e.buf = appendJSONString(e.buf, string(sub.buf))
}

func appendJSONFloat(dst []byte, f float64) []byte {
	if !IsValidFloat(f) {
		return append(dst, "null"...)
	}
	abs := math.Abs(f)
	if f >= 1<<63 || f <= -(1<<63) || (abs != 0 && abs < 1e-6) {
		return strconv.AppendFloat(dst, f, 'e', -1, 64)
	}
	start := len(dst)
	dst = strconv.AppendFloat(dst, f, 'f', -1, 64)
	if !slices.Contains(dst[start:], '.') {
		dst = append(dst, ".0"...)
	}
	return dst
}

const hexDigits = "0123456789abcdef"

func appendJSONString(dst []byte, s string) []byte {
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
			dst = append(dst, `\ufffd`...)
			i += size
			start = i
			continue
		}
		if r == '\u2028' || r == '\u2029' {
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
