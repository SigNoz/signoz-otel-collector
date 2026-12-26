package clickhousetracesexporter

import (
	"slices"
	"strings"

	"github.com/ClickHouse/clickhouse-go/v2/lib/column"
)

// Keep a few key sets per index batch so interleaved resources with different
// sizes can reuse their order. A collision only costs a sort, never a value.
type resourceKeyCache [11][]any

func (c *resourceKeyCache) ordered(values map[string]string) any {
	n := len(values)
	if n < 2 {
		return values
	}

	slot := n % len(c)
	keys := c[slot]
	if !sameResourceKeys(keys, values) {
		// Box strings once for the driver's Key method. Never overwrite a
		// previous row's keys or cache unusually wide resources.
		keys = make([]any, 0, n)
		for key := range values {
			keys = append(keys, key)
		}
		slices.SortFunc(keys, func(a, b any) int {
			return strings.Compare(a.(string), b.(string))
		})
		if n <= 100 {
			c[slot] = keys
		}
	}
	return orderedResources{keys: keys, values: values}
}

func sameResourceKeys(keys []any, values map[string]string) bool {
	if len(keys) != len(values) {
		return false
	}
	for _, key := range keys {
		if _, ok := values[key.(string)]; !ok {
			return false
		}
	}
	return true
}

// orderedResources is an append-only view for clickhouse-go. The JSON column
// and other writers continue to use the span's original resource map.
type orderedResources struct {
	keys   []any
	values map[string]string
}

var _ column.IterableOrderedMap = orderedResources{}

func (r orderedResources) Iterator() column.MapIterator {
	return &resourceIterator{orderedResources: r, index: -1}
}

// Put is only used by clickhouse-go when scanning into a map.
func (orderedResources) Put(any, any) { panic("cannot scan into orderedResources") }

type resourceIterator struct {
	orderedResources
	index int
}

func (it *resourceIterator) Next() bool {
	it.index++
	return it.index < len(it.keys)
}

func (it *resourceIterator) Key() any   { return it.keys[it.index] }
func (it *resourceIterator) Value() any { return it.values[it.keys[it.index].(string)] }
