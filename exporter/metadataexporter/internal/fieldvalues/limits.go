package fieldvalues

import (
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
	// maxResourceFieldValues is the count of values of one resource
	// attribute, in a UTC day on one collector, above which the attribute
	// leaves the id of a resource. The id has each attribute, so an
	// attribute with a new value for each process or request makes each of
	// them a new resource with all its rows. 100,000 is more than the pods
	// of a day of a large cluster, and an attribute with a value for each
	// request passes it in minutes.
	maxResourceFieldValues = 100_000
	// maxCountedResourceFields bounds the memory of the counts of a signal:
	// 4,096 attribute names of one KiB each are 4 MiB. A later name is not
	// counted and stays in the id.
	maxCountedResourceFields = 4096
	// serviceNameField has no limit, because most reads filter on it.
	serviceNameField = "service.name"
)

// valueCountRegisters gives an error of about 3% (1.04 / sqrt(1024)).
const valueCountRegisters = 1 << 10

// valueCount estimates the count of the distinct values of one field with
// HyperLogLog. It keeps no value and no hash of a value.
type valueCount [valueCountRegisters]uint8

// add reports whether the hash changed the estimate.
func (c *valueCount) add(h uint64) bool {
	i := h >> 54
	rank := uint8(bits.LeadingZeros64(h<<10|1<<9)) + 1
	if rank <= c[i] {
		return false
	}
	c[i] = rank
	return true
}

func (c *valueCount) estimate() uint64 {
	const m = valueCountRegisters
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

// overFields holds the resource attributes that are not in the id of a
// resource on a day. It is never changed after it is published.
type overFields struct {
	day   uint64
	names map[string]struct{}
}

// resourceFields counts the values of each resource attribute of a signal in
// the UTC day, and decides which attributes are over their limit. The counts
// are those of one collector, and a restart loses them.
type resourceFields struct {
	limit uint64

	mu     sync.Mutex
	day    uint64
	counts map[string]*valueCount
	// today and yesterday hold the attributes that passed the limit on that
	// day. An attribute of yesterday stays out of the id today. Without
	// that, each resource would get its full id back at 00:00 UTC, and the
	// reduced id again when the attribute passes the limit of the new day.
	today, yesterday map[string]struct{}

	// over is today and yesterday in one map, read with no lock.
	over atomic.Pointer[overFields]
}

// at returns the attributes over their limit on the day, and starts a new
// day when the day is later than the last one.
func (f *resourceFields) at(day uint64) *overFields {
	if over := f.over.Load(); over != nil && over.day >= day {
		return over
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if over := f.over.Load(); over != nil && over.day >= day {
		return over
	}
	if day == f.day+1 {
		f.yesterday = f.today
	} else {
		f.yesterday = nil
	}
	f.day, f.today, f.counts = day, nil, make(map[string]*valueCount)
	return f.publish()
}

func (f *resourceFields) publish() *overFields {
	names := make(map[string]struct{}, len(f.yesterday)+len(f.today))
	maps.Copy(names, f.yesterday)
	maps.Copy(names, f.today)
	over := &overFields{day: f.day, names: names}
	f.over.Store(over)
	return over
}

// countResource counts the values of the attributes in the id of a new
// resource, and returns the attributes over their limit after that. It is
// another overFields than over when an attribute passed its limit.
func (f *resourceFields) countResource(attrs pcommon.Map, over *overFields) *overFields {
	f.mu.Lock()
	defer f.mu.Unlock()
	passed := false
	attrs.Range(func(name string, v pcommon.Value) bool {
		if _, ok := over.names[name]; !ok && name != serviceNameField && f.count(name, valueHash(v)) {
			passed = true
		}
		return true
	})
	if passed {
		return f.publish()
	}
	return f.over.Load()
}

// countValue counts a new value of an attribute that is not in the id. An
// attribute that is out because of yesterday stays out tomorrow only when it
// passes the limit again today.
func (f *resourceFields) countValue(name string, valueHash uint64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.count(name, valueHash) {
		f.publish()
	}
}

// count reports whether the attribute passed its limit with this value.
func (f *resourceFields) count(name string, valueHash uint64) bool {
	c := f.counts[name]
	if c == nil {
		if len(f.counts) >= maxCountedResourceFields {
			return false
		}
		c = new(valueCount)
		f.counts[strings.Clone(name)] = c
	}
	if !c.add(valueHash) {
		return false
	}
	if _, ok := f.today[name]; ok || c.estimate() <= f.limit {
		return false
	}
	if f.today == nil {
		f.today = make(map[string]struct{})
	}
	f.today[strings.Clone(name)] = struct{}{}
	return true
}
