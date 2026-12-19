package fieldvalues

import (
	"encoding/binary"
	"fmt"
	"time"

	"github.com/cespare/xxhash/v2"
	"go.opentelemetry.io/collector/pdata/pcommon"

	"github.com/SigNoz/signoz-otel-collector/pkg/timebucketedset"
	"github.com/SigNoz/signoz-otel-collector/utils/flatten"
)

const (
	// valuesWindow is the time in which a resource is written one time. It
	// is a UTC day, so a read of one day has each resource that sent in it.
	valuesWindow = 24 * time.Hour
	// valuesPreWriteWindow is the end of a day in which a resource that
	// sends is also written for the next day, each resource at its own
	// moment. Without it, each collector writes each resource in the first
	// push after 00:00 UTC.
	valuesPreWriteWindow = time.Hour
	// maxValueBytes is the longest value that is stored. A longer value is
	// a text and not a value to filter on.
	maxValueBytes = 256
)

// pair is one `field = value` of a resource.
type pair struct {
	name  string
	value string
	// hash identifies the pair: the field and the value.
	hash uint64
}

// row is one row of field_values_sets: a pair of the resource with the id
// resourceHash.
type row struct {
	p            pair
	resourceHash uint64
	// seen is the time of the row in Unix milliseconds: the time of the
	// push, or the start of the next window for a row that is written ahead.
	seen int64
}

// appendResourcePairs converts the attributes of a resource to pairs, with
// the names and the values under which the exporter of the signal stores
// them. Both exporters store each resource attribute as a string.
// flattenMaps is for traces: the traces exporter stores a map attribute as
// one attribute for each leaf, with a dotted name.
//
// An attribute with an empty value, or with a value of more than
// maxValueBytes, gives no pair. It still has its key.
func appendResourcePairs(dst []pair, attrs pcommon.Map, flattenMaps bool) []pair {
	add := func(name, value string) {
		if value == "" || len(value) > maxValueBytes {
			return
		}
		field := mix64(xxhash.Sum64String(name) ^ uint64(contextResource)*0x9e3779b97f4a7c15)
		// The data type is a part of the hash of a value, so that a string
		// and a number with the same text are two values.
		valueHash := mix64(xxhash.Sum64String(value) ^ uint64(typeString)<<56)
		dst = append(dst, pair{name: name, value: value, hash: mix64(field ^ valueHash*0xff51afd7ed558ccd)})
	}
	attrs.Range(func(k string, v pcommon.Value) bool {
		if flattenMaps && v.Type() == pcommon.ValueTypeMap {
			for name, leaf := range flatten.FlattenJSON(v.Map().AsRaw(), k) {
				add(name, fmt.Sprintf("%v", leaf))
			}
			return true
		}
		add(k, v.AsString())
		return true
	})
	return dst
}

// resourceHash identifies a resource by its pairs. It adds the pair hashes,
// so the order of the attributes does not change the id.
func resourceHash(pairs []pair) uint64 {
	var sum uint64
	for i := range pairs {
		sum += pairs[i].hash
	}
	return mix64(sum ^ uint64(len(pairs)))
}

// resourceRows collects the rows of the resources of one push that have no
// rows in the window yet, or that are due to be written ahead for the next
// window.
type resourceRows struct {
	set *timebucketedset.Set
	// window is the start of the window and now the time of the push, both
	// in Unix milliseconds.
	window, now int64
	pairs       []pair
	rows        []row
	// written holds the ids of the resources with rows in this push, with
	// the start of the window of the rows. They are marked in the set only
	// after the insert passed.
	written map[uint64]int64
}

func (r *resourceRows) add(attrs pcommon.Map, flattenMaps bool) {
	r.pairs = appendResourcePairs(r.pairs[:0], attrs, flattenMaps)
	if len(r.pairs) == 0 {
		return
	}
	hash := resourceHash(r.pairs)
	if _, ok := r.written[hash]; ok {
		return
	}
	var id [8]byte
	binary.LittleEndian.PutUint64(id[:], hash)
	write, ahead := r.set.Plan(id[:], r.window, r.now)
	if !write && !ahead {
		return
	}
	// A row that is written ahead has the start of the next window as its
	// time, so that a read of the next day has it.
	window, seen := r.window, r.now
	if ahead {
		window += valuesWindow.Milliseconds()
		seen = window
	}
	if r.written == nil {
		r.written = make(map[uint64]int64)
	}
	r.written[hash] = window
	for _, p := range r.pairs {
		r.rows = append(r.rows, row{p: p, resourceHash: hash, seen: seen})
	}
}
