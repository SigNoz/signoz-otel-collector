package fieldvalues

import (
	"encoding/binary"
	"fmt"
	"time"

	"github.com/cespare/xxhash/v2"
	"go.opentelemetry.io/collector/pdata/pcommon"

	"github.com/SigNoz/signoz-otel-collector/pkg/timebucketedset"
	"github.com/SigNoz/signoz-otel-collector/utils/fingerprint"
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
}

// row is one row of field_values_sets: a pair of the resource with the id
// resourceHash.
type row struct {
	p            pair
	resourceHash uint64
	// inHash says whether the field is in the id of the resource.
	inHash bool
	// seen is the time of the row in Unix milliseconds: the time of the
	// push, or the start of the next window for a row that is written ahead.
	seen int64
}

// resourceRows collects the rows of the resources of one push that have no
// rows in the window yet, or that are due to be written ahead for the next
// window.
type resourceRows struct {
	set    *timebucketedset.Set
	fields *resourceFields
	// window is the start of the window and now the time of the push, both
	// in Unix milliseconds. day is the UTC day of now.
	window, now int64
	day         uint64
	hasher      fingerprint.MapHasher
	rows        []row
	// written holds the ids of the resources and of the values outside the
	// id that are new in this push, with the start of the window of their
	// rows. They are marked in the set only after the insert passed.
	written map[uint64]int64
}

// add looks the resource up and collects its rows when it is new. The id of
// a resource is the hash in the resource fingerprint that the logs and
// traces exporters store: the hash of all its attributes, also of those
// with no row here.
//
// An attribute over its limit of values is not in the id. Each of its values
// is written one time in a window for the id of the other attributes.
func (r *resourceRows) add(attrs pcommon.Map, flattenMaps bool) {
	over := r.fields.overLimit()
	id := r.hasher.Hash(attrs, over)
	write, ahead := r.plan(id)
	if write {
		// The values are counted only here. A resource with a new value of
		// an attribute in the id is a new resource, so a push of known
		// resources counts nothing.
		if after := r.fields.countResource(r.day, r.hasher.Attrs()); len(after) != len(over) {
			over = after
			id = r.hasher.Hash(attrs, over)
			write, ahead = r.plan(id)
		}
	}
	// The rows are of the attributes as the hasher has them: a name that
	// the map has two times has one row, with the value that is in the id.
	if write || ahead {
		seen := r.mark(id, ahead)
		for name, v := range r.hasher.Attrs() {
			if _, ok := over[name]; !ok {
				r.appendRows(name, v, flattenMaps, id, true, seen)
			}
		}
	}
	if len(over) == 0 {
		return
	}
	for name, v := range r.hasher.Attrs() {
		if _, ok := over[name]; !ok {
			continue
		}
		key := mix64(mix64(id^xxhash.Sum64String(name)) ^ valueHash(v))
		if write, ahead := r.plan(key); write || ahead {
			r.appendRows(name, v, flattenMaps, id, false, r.mark(key, ahead))
		}
	}
}

// plan says whether the id has no rows in the window yet (write), or is due
// to be written ahead for the next window (ahead).
func (r *resourceRows) plan(id uint64) (write, ahead bool) {
	if _, ok := r.written[id]; ok {
		return false, false
	}
	var key [8]byte
	binary.LittleEndian.PutUint64(key[:], id)
	return r.set.Plan(key[:], r.window, r.now)
}

// mark notes the id as written in this push and returns the time of its
// rows. A row that is written ahead has the start of the next window as its
// time, so that a read of the next day has it.
func (r *resourceRows) mark(id uint64, ahead bool) int64 {
	window, seen := r.window, r.now
	if ahead {
		window += valuesWindow.Milliseconds()
		seen = window
	}
	if r.written == nil {
		r.written = make(map[uint64]int64)
	}
	r.written[id] = window
	return seen
}

// appendRows adds the rows of one resource attribute, with the names and
// the values under which the exporter of the signal stores it. Both
// exporters store each resource attribute as a string. flattenMaps is for
// traces: the traces exporter stores a map attribute as one attribute for
// each leaf, with a dotted name.
//
// An empty value, or a value of more than maxValueBytes, gives no row. The
// attribute still has its key.
func (r *resourceRows) appendRows(name string, v pcommon.Value, flattenMaps bool, resourceHash uint64, inHash bool, seen int64) {
	if flattenMaps && v.Type() == pcommon.ValueTypeMap {
		for leaf, value := range flatten.FlattenJSON(v.Map().AsRaw(), name) {
			if s := fmt.Sprintf("%v", value); s != "" && len(s) <= maxValueBytes {
				r.rows = append(r.rows, row{p: pair{name: leaf, value: s}, resourceHash: resourceHash, inHash: inHash, seen: seen})
			}
		}
		return
	}
	if s := v.AsString(); s != "" && len(s) <= maxValueBytes {
		r.rows = append(r.rows, row{p: pair{name: name, value: s}, resourceHash: resourceHash, inHash: inHash, seen: seen})
	}
}
