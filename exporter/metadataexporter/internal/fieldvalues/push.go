package fieldvalues

import (
	"context"
	"encoding/binary"
	"math"
	"sync"
	"sync/atomic"

	"github.com/cespare/xxhash/v2"
	"go.uber.org/zap"

	"github.com/SigNoz/signoz-otel-collector/pkg/timebucketedset"
	"github.com/SigNoz/signoz-otel-collector/utils/fingerprint"
)

const (
	// valuesInsertRows is the largest insert of values. A push with more
	// new rows inserts them in parts, so that the rows that it holds have a
	// bound.
	valuesInsertRows = 1 << 17
	// maxPooledKeys keeps the lists of a large push out of the pool, so
	// that a large push does not hold its memory after it is done.
	maxPooledKeys = 1 << 16
)

type seenKey struct {
	id  uint64
	key fieldKey
}

// newSet is a set that is new in the window, with the count of the sets of
// its resource. sample is a value of a field that is over its limit. Both
// have a place in their count, which is given back when the insert fails.
type newSet struct {
	id    uint64
	count *atomic.Uint32
}

type sample struct {
	id    uint64
	field *recordField
}

// idOfWindow is an id and the start of the window of its rows.
type idOfWindow struct {
	id     uint64
	window int64
}

// push holds the work of one push: the walk over its records, and the rows
// of what is new in the window.
type push struct {
	w   *Writer
	ctx context.Context
	// ids holds the ids with rows in the window, and sets counts the new
	// sets of each resource in the day.
	ids  *timebucketedset.Set
	sets *setCounts
	// window is the start of the window and now the time of the push, both
	// in Unix milliseconds. day is the UTC day of now.
	window, now int64
	day         uint64
	// values is false in the time after a failed insert. The push then
	// records its keys only.
	values bool

	hasher fingerprint.MapHasher
	// pairs holds the fields of the record that the walk is at. The fields
	// of its scope are first.
	pairs []pair
	// keys holds the keys of the push. They are listed before the writer
	// lock is taken: under the lock, only the check of each key is left.
	// keySlots keeps most keys from being in the list more than one time.
	keys     []seenKey
	keySlots [1 << 10]uint64

	rows []row
	// written holds the ids that are new in this push, with the start of
	// the window of their rows. They are marked in the set only after the
	// insert passed.
	written map[idOfWindow]struct{}
	// known holds ids with rows in the window, so that ids is asked for
	// most of them one time in a push.
	known [1 << 12]uint64
	// overflowed holds the sets that had no room in the count of their
	// resource in this push, so that the next record of such a set does not
	// ask for room again.
	overflowed [1 << 8]uint64
	newSets    []newSet
	samples    []sample
	// room is the count of ids that the window still takes for the sets
	// of metrics, and roomAhead that of the next window. noRoom says that
	// the push left an id out.
	room, roomAhead int
	noRoom          bool

	// labels holds the labels of the data point that the walk is at, and
	// resourceNames the names of the attributes of its resource.
	// seriesKeys keeps the keys of most series from being listed for each
	// of their points.
	labels             []label
	resourceNames      []string
	resourceNameHashes []uint64
	// outOfID has the places in resourceNames of the attributes that are
	// out of the id of the resource.
	outOfID []int
	// quantileOfResource says that the resource has an attribute with the
	// name of the label of the quantiles of a summary.
	quantileOfResource bool
	seriesKeys         [1 << 12]uint64
}

var pushPool = sync.Pool{New: func() any { return &push{written: make(map[idOfWindow]struct{})} }}

// release gives the push back to the pool. Its lists have strings of the
// data of the push, so they are cleared.
func (p *push) release() {
	if cap(p.keys) > maxPooledKeys || cap(p.rows) > valuesInsertRows {
		return
	}
	clear(p.pairs[:cap(p.pairs)])
	clear(p.keys)
	clear(p.rows[:cap(p.rows)])
	clear(p.written)
	clear(p.labels[:cap(p.labels)])
	clear(p.resourceNames[:cap(p.resourceNames)])
	*p = push{pairs: p.pairs[:0], keys: p.keys[:0], rows: p.rows[:0], written: p.written, newSets: p.newSets[:0], samples: p.samples[:0], labels: p.labels[:0], resourceNames: p.resourceNames[:0], resourceNameHashes: p.resourceNameHashes[:0], outOfID: p.outOfID[:0]}
	pushPool.Put(p)
}

func (p *push) seeKey(k fieldKey) uint64 {
	id := k.id()
	p.seeKeyID(id, k)
	return id
}

func (p *push) seeKeyID(id uint64, k fieldKey) {
	if slot := &p.keySlots[id%uint64(len(p.keySlots))]; *slot != id {
		*slot = id
		p.keys = append(p.keys, seenKey{id: id, key: k})
	}
}

// addField adds a field with no value to the record of the walk.
func (p *push) addField(ctx fieldContext, dataType dataType, name string) *pair {
	k := fieldKey{ctx: ctx, dataType: dataType, name: name}
	p.pairs = append(p.pairs, pair{key: k, id: p.seeKey(k)})
	return &p.pairs[len(p.pairs)-1]
}

// addString adds a string field. An empty value, or a value of more than
// maxValueBytes, is not stored: the field then has its key only.
func (p *push) addString(ctx fieldContext, dataType dataType, name, value string) {
	pr := p.addField(ctx, dataType, name)
	if p.values && value != "" && len(value) <= maxValueBytes {
		pr.str = value
		p.setValue(pr, xxhash.Sum64String(value))
	}
}

// addNumber adds a number field. NaN and the infinities are not stored.
func (p *push) addNumber(ctx fieldContext, dataType dataType, name string, value float64) {
	pr := p.addField(ctx, dataType, name)
	if p.values && !math.IsNaN(value) && !math.IsInf(value, 0) {
		pr.num = value
		// The count of values needs a hash: the bits of the numbers of a
		// small range differ only in a few places.
		p.setValue(pr, mix64(math.Float64bits(value)))
	}
}

func (p *push) addBool(ctx fieldContext, dataType dataType, name string, value bool) {
	if value {
		p.addString(ctx, dataType, name, "true")
	} else {
		p.addString(ctx, dataType, name, "false")
	}
}

// setValue gives the pair its hashes and the count of its field. A field
// that is new gets a count while there is room for it.
func (p *push) setValue(pr *pair, value uint64) {
	pr.value = value
	pr.hash = mix64(pr.id ^ mix64(value))
	pr.field = p.w.records.get(pr.id)
	if pr.field == nil && !p.w.records.full.Load() {
		pr.field = p.w.records.admit(pr.key, pr.id)
		if p.w.records.full.Load() {
			p.w.warn("the count of the fields with values is at its limit: a field that is new has its key only", zap.Int("fields", p.w.records.max))
		}
	}
}

// plan says whether the id has no rows in the window yet (write), or is due
// to be written ahead for the next window (ahead).
func (p *push) plan(id uint64) (write, ahead bool) {
	slot := &p.known[id%uint64(len(p.known))]
	if *slot == id && id != 0 {
		return false, false
	}
	if _, ok := p.written[idOfWindow{id: id, window: p.window}]; ok {
		return false, false
	}
	if _, ok := p.written[idOfWindow{id: id, window: p.window + valuesWindow.Milliseconds()}]; ok {
		return false, false
	}
	var key [8]byte
	binary.LittleEndian.PutUint64(key[:], id)
	write, ahead = p.ids.Plan(key[:], p.window, p.now)
	if !write && !ahead {
		*slot = id
	}
	return write, ahead
}

// planValue is plan for the id of a set, of a pair outside a set or of a
// metric of a resource. For metrics such an id is left out when the set of
// ids has no room for it. A set of ids that is full drops its oldest ids,
// and a series comes again at each interval of its metric, so the rows of
// the dropped ids would be written again at each push. The ids of resources
// have no such bound.
func (p *push) planValue(id uint64) (write, ahead bool) {
	write, ahead = p.plan(id)
	if p.w.maxIDs > 0 && ((write && p.room <= 0) || (ahead && p.roomAhead <= 0)) {
		p.noRoom = true
		return false, false
	}
	return write, ahead
}

// mark notes the id as written in this push and returns the time of its
// rows. A row that is written ahead has the start of the next window as its
// time, so that a read of the next day has it.
func (p *push) mark(id uint64, ahead bool) int64 {
	window, seen := p.window, p.now
	if ahead {
		window += valuesWindow.Milliseconds()
		seen = window
		p.roomAhead--
	} else {
		p.room--
	}
	p.written[idOfWindow{id: id, window: window}] = struct{}{}
	return seen
}

// newValueOfMetric says whether the id of a value of a metric, or of a row
// of a metric in field_days_over_limit, has no row yet and has room in the
// set of ids. Such an id is looked up at the moment at which a resource is
// written for the metric, and for the window of that write: with a moment
// of its own, a value that only this resource has would wait for a moment
// that no later push asks about.
func (p *push) newValueOfMetric(id uint64, ahead bool) bool {
	window := p.window
	if ahead {
		window += valuesWindow.Milliseconds()
	}
	// One push can need the id for this window and for the next one: a
	// resource that is new has the value now, and a known one is written
	// ahead.
	if _, ok := p.written[idOfWindow{id: id, window: window}]; ok {
		return false
	}
	var key [8]byte
	binary.LittleEndian.PutUint64(key[:], id)
	if p.ids.Has(key[:], window) {
		return false
	}
	if (ahead && p.roomAhead <= 0) || (!ahead && p.room <= 0) {
		p.noRoom = true
		return false
	}
	return true
}

func (p *push) flushIfFull() {
	if len(p.rows) >= valuesInsertRows {
		p.w.writeRows(p.ctx, p)
	}
}
