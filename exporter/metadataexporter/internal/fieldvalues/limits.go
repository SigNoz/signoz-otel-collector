package fieldvalues

import (
	"iter"
	"maps"
	"math"
	"math/bits"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/cespare/xxhash/v2"
	"go.opentelemetry.io/collector/pdata/pcommon"
)

const (
	// maxResourceFieldValues is the count of new values of one resource
	// attribute, in a UTC day on one collector, above which the attribute
	// leaves the id of a resource. The id has each attribute, so an
	// attribute with a new value for each process or request makes each of
	// them a new resource with all its rows. The limit must be above the
	// new pods or hosts of a day, which are values that a user filters on,
	// and far below an attribute with a value for each request.
	maxResourceFieldValues = 100_000
	// maxCountedResourceFields bounds the memory of the counts of a signal:
	// 4,096 attribute names of one KiB each are 4 MiB. A later name is not
	// counted and stays in the id. It also bounds the attributes that are
	// out of the id.
	maxCountedResourceFields = 4096
	// serviceNameField has no limit, because most reads filter on it.
	serviceNameField = "service.name"
)

// resourceValueRegisters gives an error of about 3% (1.04 / sqrt(1024)) for
// the count of the values of a resource attribute.
const resourceValueRegisters = 1 << 10

// valueCount estimates the count of the distinct values of one field with
// HyperLogLog. It keeps no value and no hash of a value. Its length is the
// count of its registers, which is a power of two.
type valueCount []uint8

// add reports whether the hash changed the estimate.
func (c valueCount) add(h uint64) bool {
	p := bits.TrailingZeros(uint(len(c)))
	i := h >> (64 - p)
	rank := uint8(bits.LeadingZeros64(h<<p|1<<(p-1))) + 1
	if rank <= c[i] {
		return false
	}
	c[i] = rank
	return true
}

func (c valueCount) estimate() uint64 {
	m := float64(len(c))
	sum, empty := 0.0, 0
	for _, rank := range c {
		sum += math.Ldexp(1, -int(rank))
		if rank == 0 {
			empty++
		}
	}
	e := 0.7213 / (1 + 1.079/m) * m * m / sum
	// A low count is more exact from the registers that are still empty.
	if e <= 2.5*m && empty > 0 {
		e = m * math.Log(m/float64(empty))
	}
	return uint64(math.Round(e))
}

func valueHash(v pcommon.Value) uint64 {
	return xxhash.Sum64String(v.AsString())
}

// overField is a field and the UTC day on which a collector counted more
// values of it than its limit. It is one row of field_days_over_limit.
type overField struct {
	key fieldKey
	day uint64
}

// resourceFields counts the new values of each resource attribute of a
// signal in the UTC day, and holds the attributes over their limit. The
// counts are those of one collector, and a restart loses them.
type resourceFields struct {
	limit uint64
	// passed gets each attribute that passes its limit by the count of this
	// collector. It runs under the lock.
	passed func(overField)

	mu     sync.Mutex
	day    uint64
	counts map[string]valueCount
	// outside counts the new values of outsideDay of each attribute that is
	// out of the id.
	outsideDay uint64
	outside    map[string]uint64

	// over holds the attributes that are not in the id of a resource: those
	// that passed their limit here, and those with a row of another
	// collector. It is replaced and never changed, so it is read with no
	// lock. An attribute stays in it until the collector restarts. If it
	// came back on a later day, the ids that were written ahead for that
	// day would not be the ids of the day, and each resource would be
	// written at 00:00 UTC.
	over atomic.Pointer[map[string]struct{}]
}

func (f *resourceFields) overLimit() map[string]struct{} {
	if over := f.over.Load(); over != nil {
		return *over
	}
	return nil
}

// countResource counts the values of the attributes in the id of a resource
// that is new on the day, and returns the attributes over their limit after
// that. attrs has each name one time, with the value that is in the id.
func (f *resourceFields) countResource(day uint64, attrs iter.Seq2[string, pcommon.Value]) map[string]struct{} {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.counts == nil || day > f.day {
		f.day, f.counts = day, make(map[string]valueCount)
	}
	over := f.overLimit()
	var passed []string
	for name, v := range attrs {
		if _, ok := over[name]; ok || name == serviceNameField {
			continue
		}
		c := f.counts[name]
		if c == nil {
			if len(f.counts) >= maxCountedResourceFields {
				continue
			}
			c = make(valueCount, resourceValueRegisters)
			f.counts[strings.Clone(name)] = c
		}
		if c.add(valueHash(v)) && c.estimate() > f.limit && len(over)+len(passed) < maxCountedResourceFields {
			passed = append(passed, name)
		}
	}
	if len(passed) == 0 {
		return over
	}
	next := make(map[string]struct{}, len(over)+len(passed))
	maps.Copy(next, over)
	for _, name := range passed {
		delete(f.counts, name)
		name = strings.Clone(name)
		next[name] = struct{}{}
		f.passed(overField{key: fieldKey{ctx: contextResource, dataType: typeString, name: name}, day: day})
	}
	f.over.Store(&next)
	return next
}

// countOutside counts a new value of an attribute that is out of the id.
// An attribute with more new values in the day than its limit gets a row
// for the day, so that it stays out on a collector that starts.
func (f *resourceFields) countOutside(day uint64, name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.outside == nil || day > f.outsideDay {
		f.outsideDay, f.outside = day, make(map[string]uint64)
	}
	n, counted := f.outside[name]
	if !counted {
		name = strings.Clone(name)
	}
	f.outside[name] = n + 1
	if n == f.limit {
		f.passed(overField{key: fieldKey{ctx: contextResource, dataType: typeString, name: name}, day: day})
	}
}

// markOver takes the attributes out of the id of a resource, as their rows
// in the database say.
func (f *resourceFields) markOver(names []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	over := f.overLimit()
	next := make(map[string]struct{}, len(over)+len(names))
	maps.Copy(next, over)
	for _, name := range names {
		if name != serviceNameField && len(next) < maxCountedResourceFields {
			next[name] = struct{}{}
			delete(f.counts, name)
		}
	}
	if len(next) != len(over) {
		f.over.Store(&next)
	}
}

const (
	// maxRecordFieldValues is the count of new values of one field of the
	// records, in a UTC day on one collector, above which the field leaves
	// the hash of a set. Each value of a field in the hash can make a new
	// set, with a row for each field of the record.
	maxRecordFieldValues = 1 << 10
	// maxTopLevelFieldValues is that count for a field of the span or of
	// the log itself, such as the name of a span. Most reads filter on such
	// a field, so it stays in the hash for more values.
	maxTopLevelFieldValues = 1 << 12
	// maxNumericFieldValues is that count for a number field in any
	// context. A number with more values is a measure, such as a duration
	// or a size, and not a value that a user picks from a list.
	maxNumericFieldValues = 1 << 6
	// maxBodyFieldValues is that count for the other fields of a JSON log
	// body. A body has more fields than the attributes of a record, and
	// fewer of them are fields that a user filters on.
	maxBodyFieldValues = 1 << 7
	// maxBodyValuesInSet is the count of values of body fields in the hash
	// of one set. The fields of a body with more are all out of the hash:
	// with a part of them in it, the set would depend on the order of the
	// fields in the body.
	maxBodyValuesInSet = 1 << 5
	// maxCountedRecordFields bounds the memory of the counts of a signal:
	// 16,384 fields of 256 bytes each are 4 MiB. A later field is not
	// counted and has its key only.
	maxCountedRecordFields = 1 << 14
	// recordValueRegisters gives an error of about 6.5% (1.04 / sqrt(256)).
	recordValueRegisters = 1 << 8
	// maxMetricLabelSetValues is that count for a label of one metric. A
	// label in the hash makes each of its values a set with a row for each
	// label of the series. The limit is above the values of a label that a
	// user groups by, such as a route or a status, and below those of a
	// label with a value for each pod of a large cluster.
	maxMetricLabelSetValues = 5000
	// maxMetricLabelValues is the count of new values of a day that are
	// written for a label that is out of the hash. Such a label often names
	// what a resource attribute names, such as the pod or the host of a
	// Prometheus exporter, so it has the limit of a resource attribute.
	maxMetricLabelValues = maxResourceFieldValues
	// maxCountedMetricLabels bounds the memory of the counts of metrics. A
	// label is counted for each metric, so the bound is above that of the
	// fields of logs. With metricValueRegisters, 131,072 counts are 8 MiB.
	maxCountedMetricLabels = 1 << 17
	// metricValueRegisters gives an error of about 13% (1.04 / sqrt(64)).
	metricValueRegisters = 1 << 6
	// maxSetsPerResource is the count of new sets of one resource, in a UTC
	// day on one collector, above which the fields of its records go to its
	// overflow set. It bounds the rows of a resource whose fields have many
	// combinations of values.
	maxSetsPerResource = 1 << 14
)

type recordField struct {
	key fieldKey
	// id is that of the key of the field.
	id    uint64
	limit uint64
	// sample is the count of new values of a day that are written after
	// out, less one.
	sample uint64
	// out says that the field passed its limit of values, here or on
	// another collector. From then until the collector restarts it is not
	// in the hash of a set, and its values are a sample. If it came back on
	// a later day, the ids of the sets that were written ahead for that day
	// would not be the ids of the day.
	out atomic.Bool
	// samples has the UTC day in its high half, and in its low half the
	// count of the sample values of the day, with those of the inserts that
	// are not done yet.
	samples atomic.Uint64
	// count is nil after out. The lock of recordFields guards it.
	count valueCount
}

// sampleFull says whether the sample of the day has sample + 1 values. For
// logs and traces that is one more than the limit of the field, so that a
// reader can see that the field is over it.
func (f *recordField) sampleFull(day uint64) bool {
	s := f.samples.Load()
	return s>>32 >= day && s&math.MaxUint32 > f.sample
}

// reserveSample takes a place in the sample of the day. It returns the count
// of the sample with that place, and 0 when the sample is full.
func (f *recordField) reserveSample(day uint64) uint64 {
	for {
		s := f.samples.Load()
		next := s + 1
		switch {
		case s>>32 < day:
			next = day<<32 | 1
		case s&math.MaxUint32 > f.sample:
			return 0
		}
		if f.samples.CompareAndSwap(s, next) {
			return next & math.MaxUint32
		}
	}
}

func (f *recordField) releaseSample(day uint64) {
	for {
		s := f.samples.Load()
		if s>>32 != day || s&math.MaxUint32 == 0 || f.samples.CompareAndSwap(s, s-1) {
			return
		}
	}
}

// recordFields counts the new values of each field of the records of a
// signal in the UTC day. The counts are those of one collector, and a
// restart loses them.
type recordFields struct {
	limit, topLevelLimit uint64
	// sample is recordField.sample of each field, or 0 for the limit of the
	// field.
	sample uint64
	// max is the most fields with a count, and registers the length of
	// each count.
	max, registers int
	// passed gets each field that passes its limit by the count of this
	// collector. It runs under the lock.
	passed func(overField)

	mu  sync.Mutex
	day uint64
	n   int
	// outInDatabase holds the ids of the keys with a row in the database.
	// A field that is new here starts out of the hash when it has one.
	outInDatabase map[uint64]struct{}
	// sampled holds the ids of the keys with a row of sampledDay at the
	// last read. A field that is new here starts that day with a full
	// sample when it has one.
	sampledDay uint64
	sampled    map[uint64]struct{}

	// table holds the counted fields: each at the place of its id, or at
	// the next free place after it. A field is added under the lock and
	// never removed, so the table is read with no lock. It has two places
	// for each field, so a search ends at a free place soon.
	table []atomic.Pointer[recordField]
	full  atomic.Bool
}

func newRecordFields(limit, topLevelLimit, sample uint64, max, registers int, passed func(overField)) *recordFields {
	return &recordFields{limit: limit, topLevelLimit: topLevelLimit, sample: sample, max: max, registers: registers, passed: passed, table: make([]atomic.Pointer[recordField], 2*max)}
}

func (f *recordFields) get(id uint64) *recordField {
	for i := id % uint64(len(f.table)); ; i = (i + 1) % uint64(len(f.table)) {
		if field := f.table[i].Load(); field == nil || field.id == id {
			return field
		}
	}
}

// admit gives the field a count when there is room, and returns it.
func (f *recordFields) admit(k fieldKey, id uint64) *recordField {
	f.mu.Lock()
	defer f.mu.Unlock()
	i := id % uint64(len(f.table))
	for ; ; i = (i + 1) % uint64(len(f.table)) {
		field := f.table[i].Load()
		if field == nil {
			break
		}
		if field.id == id {
			return field
		}
	}
	if f.n >= f.max {
		return nil
	}
	limit := f.limit
	switch {
	case k.dataType == typeInt64 || k.dataType == typeFloat64 || k.dataType == typeArrayInt64 || k.dataType == typeArrayFloat64:
		limit = maxNumericFieldValues
	case k.ctx == contextBody:
		limit = maxBodyFieldValues
	case k.ctx == contextSpan || k.ctx == contextLog:
		limit = f.topLevelLimit
	}
	// The field outlives the data of the push.
	k.name = strings.Clone(k.name)
	k.metric, k.suffix = strings.Clone(k.metricName()), ""
	sample := f.sample
	if sample == 0 {
		sample = limit
	}
	field := &recordField{key: k, id: id, limit: limit, sample: sample}
	if _, out := f.outInDatabase[id]; out {
		field.out.Store(true)
	} else {
		field.count = make(valueCount, f.registers)
	}
	if _, ok := f.sampled[id]; ok {
		field.samples.Store(f.sampledDay<<32 | (sample + 1))
	}
	f.table[i].Store(field)
	f.n++
	f.full.Store(f.n >= f.max)
	return field
}

// count counts the values of the pairs, and reports whether a pair in the
// hash of its set has a field that is over its limit now. The caller counts
// only what it is about to write, so a push of known sets counts nothing.
func (f *recordFields) count(day uint64, pairs []pair) (passed bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if day > f.day {
		f.day = day
		for i := range f.table {
			if field := f.table[i].Load(); field != nil {
				clear(field.count)
			}
		}
	}
	for i := range pairs {
		field := pairs[i].field
		switch {
		case field == nil:
		case field.count == nil:
			passed = passed || pairs[i].in
		case field.count.add(pairs[i].value) && field.count.estimate() > field.limit:
			field.out.Store(true)
			field.count = nil
			passed = true
			f.passed(overField{key: field.key, day: day})
		}
	}
	return passed
}

// markOut takes the fields out of the hash of a set, as their rows in the
// database say. A field with a row of sampledDay, the UTC day of the read,
// has a full sample for that day. sampledDay is 0 for metrics.
func (f *recordFields) markOut(fields []overField, sampledDay uint64) {
	out := make(map[uint64]struct{}, len(fields))
	var sampled map[uint64]struct{}
	for _, field := range fields {
		id := field.key.id()
		out[id] = struct{}{}
		if sampledDay != 0 && field.day >= sampledDay {
			if sampled == nil {
				sampled = make(map[uint64]struct{})
			}
			sampled[id] = struct{}{}
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.outInDatabase = out
	f.sampledDay, f.sampled = sampledDay, sampled
	for i := range f.table {
		field := f.table[i].Load()
		if field == nil {
			continue
		}
		if _, ok := out[field.id]; ok {
			field.out.Store(true)
			field.count = nil
		}
		if _, ok := sampled[field.id]; ok {
			// A push can reserve a sample at the same time, and can be in
			// a later day already.
			full := sampledDay<<32 | (field.sample + 1)
			for s := field.samples.Load(); s < full && !field.samples.CompareAndSwap(s, full); s = field.samples.Load() {
			}
		}
	}
}

// setCounts counts the new sets of each resource in one UTC day, with those
// of the inserts that are not done yet. The count of a resource is at the
// place of its id. Resources with the same place share one count, and reach
// the limit sooner. 65,536 places are 256 KiB.
type setCounts struct {
	day    uint64
	counts [1 << 16]atomic.Uint32
}

func (c *setCounts) of(resource uint64) *atomic.Uint32 {
	return &c.counts[mix64(resource)>>48]
}
