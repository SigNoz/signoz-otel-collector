package fingerprint

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"go.opentelemetry.io/collector/pdata/pcommon"
)

const (
	offset64      uint64 = 14695981039346656037
	prime64       uint64 = 1099511628211
	separatorByte byte   = 255
)

// hashAdd adds a string to a fnv64a hash value, returning the updated hash.
func hashAdd(h uint64, s string) uint64 {
	for i := 0; i < len(s); i++ {
		h ^= uint64(s[i])
		h *= prime64
	}
	return h
}

// hashAddByte adds a byte to a fnv64a hash value, returning the updated hash.
func hashAddByte(h uint64, b byte) uint64 {
	h ^= uint64(b)
	h *= prime64
	return h
}

// FingerprintHash calculates a fingerprint of SORTED BY NAME labels.
// It is adopted from labelSetToFingerprint, but avoids type conversions and memory allocations.
func FingerprintHash(attribs map[string]any) uint64 {
	if len(attribs) == 0 {
		return offset64
	}

	keys := []string{}
	for k := range attribs {
		keys = append(keys, k)
	}

	sort.Strings(keys)

	sum := offset64
	for _, k := range keys {
		sum = hashAdd(sum, k)
		sum = hashAddByte(sum, separatorByte)
		sum = hashAdd(sum, fmt.Sprintf("%v", attribs[k]))
		sum = hashAddByte(sum, separatorByte)
	}
	return sum
}

// MapHasher gives FingerprintHash(attrs.AsRaw()) for a pcommon.Map without
// the copy of the map. It keeps a buffer between calls, so one MapHasher
// must not be used by two goroutines at the same time.
//
// Hash leaves out the attributes with a name in skip, as if the map did not
// have them.
type MapHasher struct {
	attrs []mapAttr
}

type mapAttr struct {
	name  string
	value pcommon.Value
}

func (h *MapHasher) Hash(attrs pcommon.Map, skip map[string]struct{}) uint64 {
	h.attrs = h.attrs[:0]
	attrs.Range(func(k string, v pcommon.Value) bool {
		if _, ok := skip[k]; !ok {
			h.attrs = append(h.attrs, mapAttr{name: k, value: v})
		}
		return true
	})
	slices.SortStableFunc(h.attrs, func(a, b mapAttr) int { return strings.Compare(a.name, b.name) })

	sum := offset64
	for i, a := range h.attrs {
		// AsRaw keeps the last value of a name that the map has two times.
		if i+1 < len(h.attrs) && h.attrs[i+1].name == a.name {
			continue
		}
		sum = hashAdd(sum, a.name)
		sum = hashAddByte(sum, separatorByte)
		if a.value.Type() == pcommon.ValueTypeStr {
			sum = hashAdd(sum, a.value.Str())
		} else {
			sum = hashAdd(sum, fmt.Sprintf("%v", a.value.AsRaw()))
		}
		sum = hashAddByte(sum, separatorByte)
	}
	clear(h.attrs)
	return sum
}
