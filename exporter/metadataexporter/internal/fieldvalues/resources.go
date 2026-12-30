package fieldvalues

import (
	"fmt"
	"strconv"
	"time"

	"github.com/cespare/xxhash/v2"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pipeline"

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

// isStoredValue says whether a string value has a row. A value that is
// empty or of ASCII white space only, that has a line break, or that is
// longer than maxValueBytes is not a value to filter on. It runs for each
// string of each record, so it reads the value one time.
func isStoredValue(value string) bool {
	if len(value) > maxValueBytes {
		return false
	}
	blank := true
	for i := 0; i < len(value); i++ {
		switch value[i] {
		case '\n', '\r':
			return false
		case ' ', '\t', '\v', '\f':
		default:
			blank = false
		}
	}
	return !blank
}

func (p *push) seeResourceKeys(attrs pcommon.Map, flattenMaps bool) {
	attrs.Range(func(name string, v pcommon.Value) bool {
		if flattenMaps && v.Type() == pcommon.ValueTypeMap {
			p.seeFlatKeys(name, v)
		} else {
			p.seeKey(fieldKey{ctx: contextResource, dataType: typeString, name: name})
		}
		return true
	})
}

// addResource looks the resource up and collects its rows when it is new.
// The id of a resource is the hash in the resource fingerprint that the
// logs and traces exporters store: the hash of all its attributes, also of
// those with no row here.
//
// An attribute over its limit of values is not in the id. Each of its values
// is written one time in a window for the id of the other attributes.
//
// It returns the id, which the rows of the records of the resource have.
func (p *push) addResource(attrs pcommon.Map, flattenMaps bool) uint64 {
	if !p.values {
		return 0
	}
	fields := p.w.fields
	over := fields.overLimit()
	id := p.hasher.Hash(attrs, over)
	write, ahead := p.plan(id)
	if write {
		// The values are counted only here. A resource with a new value of
		// an attribute in the id is a new resource, so a push of known
		// resources counts nothing.
		if after := fields.countResource(p.day, p.hasher.Attrs()); len(after) != len(over) {
			over = after
			id = p.hasher.Hash(attrs, over)
			write, ahead = p.plan(id)
		}
	}
	// The rows are of the attributes as the hasher has them: a name that
	// the map has two times has one row, with the value that is in the id.
	if write || ahead {
		seen := p.mark(id, ahead)
		for name, v := range p.hasher.Attrs() {
			if _, ok := over[name]; !ok {
				p.addResourceRows(name, v, flattenMaps, id, true, seen)
			}
		}
	}
	for name, v := range p.hasher.Attrs() {
		if _, ok := over[name]; !ok {
			continue
		}
		key := mix64(mix64(id^xxhash.Sum64String(name)) ^ valueHash(v))
		if write, ahead := p.plan(key); write || ahead {
			if write {
				fields.countOutside(p.day, name)
			}
			p.addResourceRows(name, v, flattenMaps, id, false, p.mark(key, ahead))
		}
	}
	p.flushIfFull()
	return id
}

// seeFlatKeys records the keys of the leaves of a map attribute of the
// resource of a span, as utils/flatten names them: a dot between the
// levels, and the index for the items of a slice. The leaves are strings.
func (p *push) seeFlatKeys(name string, v pcommon.Value) {
	switch v.Type() {
	case pcommon.ValueTypeMap:
		v.Map().Range(func(k string, child pcommon.Value) bool {
			p.seeFlatKeys(name+"."+k, child)
			return true
		})
	case pcommon.ValueTypeSlice:
		items := v.Slice()
		for i := 0; i < items.Len(); i++ {
			p.seeFlatKeys(name+"."+strconv.Itoa(i), items.At(i))
		}
	default:
		p.seeKey(fieldKey{ctx: contextResource, dataType: typeString, name: name})
	}
}

// addResourceRows adds the rows of one resource attribute, with the names
// and the values under which the exporter of the signal stores it. Both
// exporters store each resource attribute as a string. flattenMaps is for
// traces: the traces exporter stores a map attribute as one attribute for
// each leaf, with a dotted name.
//
// A value that isStoredValue refuses gives no row. The attribute still has
// its key.
func (p *push) addResourceRows(name string, v pcommon.Value, flattenMaps bool, resourceHash uint64, inHash bool, seen int64) {
	// For metrics this name is the field of the rows that say which metrics
	// a resource has, and the metrics exporter stores the name of the metric
	// under it.
	if name == metricNameField && p.w.signal == pipeline.SignalMetrics {
		return
	}
	if flattenMaps && v.Type() == pcommon.ValueTypeMap {
		for leaf, value := range flatten.FlattenJSON(v.Map().AsRaw(), name) {
			if s := fmt.Sprintf("%v", value); isStoredValue(s) {
				p.rows = append(p.rows, row{key: fieldKey{ctx: contextResource, dataType: typeString, name: leaf}, str: s, resourceHash: resourceHash, inHash: inHash, seen: seen})
			}
		}
		return
	}
	if s := v.AsString(); isStoredValue(s) {
		p.rows = append(p.rows, row{key: fieldKey{ctx: contextResource, dataType: typeString, name: name}, str: s, resourceHash: resourceHash, inHash: inHash, seen: seen})
	}
}
