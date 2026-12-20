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

// resourceFields counts the new values of each resource attribute of a
// signal in the UTC day, and holds the attributes over their limit. The
// counts are those of one collector, and a restart loses them.
type resourceFields struct {
	limit uint64

	mu     sync.Mutex
	day    uint64
	counts map[string]*valueCount

	// over holds the attributes that are not in the id of a resource. It is
	// replaced and never changed, so it is read with no lock. An attribute
	// stays in it until the collector restarts. If it came back on a later
	// day, the ids that were written ahead for that day would not be the
	// ids of the day, and each resource would be written at 00:00 UTC.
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
		f.day, f.counts = day, make(map[string]*valueCount)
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
			c = new(valueCount)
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
		next[strings.Clone(name)] = struct{}{}
		delete(f.counts, name)
	}
	f.over.Store(&next)
	return next
}
