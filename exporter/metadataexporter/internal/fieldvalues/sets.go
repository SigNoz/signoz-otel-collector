package fieldvalues

import "math/bits"

const (
	// overflowSet is the id of the set that holds the fields of a resource
	// at its limit of sets. 0 is the id of the rows of a resource.
	overflowSet = 1
	// outsideSeed keeps the id of a pair outside the hash apart from the id
	// of a set of its resource.
	outsideSeed = 0x9e3779b97f4a7c15
)

// setOf marks the pairs that are in the hash of the set of their record,
// and gives the id of the set. The id does not depend on the order of the
// pairs. outside says whether a pair with a value is not in the hash.
func setOf(pairs []pair) (id uint64, outside bool) {
	var sum, n uint64
	for i := range pairs {
		pr := &pairs[i]
		pr.in = pr.field != nil && !pr.field.out.Load()
		if pr.in {
			sum += pr.hash
			n++
		} else if pr.field != nil {
			outside = true
		}
	}
	id = mix64(sum ^ n<<48)
	if id <= overflowSet {
		id += overflowSet + 1
	}
	return id, outside
}

// addRecord looks the set of a record up and collects the rows of what is
// new in the window. A set is the pairs of one record that are in the hash:
// each field with a value that is stored and with a count under its limit.
// A new set has a row for each of its pairs.
//
// Three kinds of pairs are not in the hash of a set. Each is written one
// time in a window for its resource, with the set of the record that had it
// first:
//
//   - a field of a span event: fields is the fields of the span, and events
//     those of its events;
//   - a field over its limit of values, as a sample of its values;
//   - each field of a resource at its limit of sets. These rows have the
//     overflow set of the resource.
func (p *push) addRecord(resource uint64, fields, events []pair) {
	p.deduped = false
	var set, id uint64
	var outside, write, ahead, overflowed bool
	var overflow *uint64
	for {
		set, outside = setOf(fields)
		id = mix64(resource ^ set)
		overflow = &p.overflowed[id%uint64(len(p.overflowed))]
		if overflowed = *overflow == id; overflowed {
			break
		}
		write, ahead = p.plan(id)
		// The values are counted only for a set that is new. A field that
		// passes its limit with them leaves the hash of this set also.
		if !write || !p.w.records.count(p.day, fields) {
			break
		}
	}
	count := p.sets.of(resource)
	switch {
	case overflowed:
		set = overflowSet
	case write && count.Add(1) > p.w.maxSets:
		count.Add(^uint32(0))
		*overflow = id
		set = overflowSet
		for i := range fields {
			if fields[i].in {
				p.addOutside(resource, set, fields, i)
			}
		}
	case write || ahead:
		seen := p.mark(id, ahead)
		if write {
			p.newSets = append(p.newSets, newSet{id: id, count: count})
		}
		for i := range fields {
			if fields[i].in && !p.shadowed(fields, i) {
				p.rows = append(p.rows, fields[i].row(resource, set, true, seen))
			}
		}
	}
	if outside {
		for i := range fields {
			if !fields[i].in {
				p.addOutside(resource, set, fields, i)
			}
		}
	}
	for i := range events {
		p.addOutside(resource, set, events, i)
	}
}

// addOutside collects the row of a pair that is not in the hash of the set,
// when the resource has no row of the pair in the window.
func (p *push) addOutside(resource, set uint64, pairs []pair, i int) {
	pr := &pairs[i]
	if pr.field == nil {
		return
	}
	over := pr.field.out.Load()
	if over && pr.field.sampleFull(p.day) {
		return
	}
	id := mix64(mix64(resource^outsideSeed) ^ pr.hash)
	write, ahead := p.plan(id)
	// A sample is of the values of one day, so it is not written ahead.
	if !write && (!ahead || over) || p.shadowed(pairs, i) {
		return
	}
	switch {
	case over:
		if !pr.field.reserveSample(p.day) {
			return
		}
		p.samples = append(p.samples, sample{id: id, field: pr.field})
		// A full sample says that the field still has more new values in
		// the day than its limit. The row of the day keeps the field out
		// on a collector that starts.
		if pr.field.sampleFull(p.day) {
			p.w.fieldPassed(overField{key: pr.field.key, day: p.day})
		}
	case write && !pr.in:
		// The fields of a record are counted with its set. A field of an
		// event is counted here.
		p.w.records.count(p.day, pairs[i:i+1])
	}
	p.rows = append(p.rows, pr.row(resource, set, false, p.mark(id, ahead)))
}

// shadowed says whether the record has the key of pairs[i] one more time
// after it. The pairs of a record are marked one time, and only for a
// record with a new row.
func (p *push) shadowed(pairs []pair, i int) bool {
	if pairs[i].repeats {
		return false
	}
	if !p.deduped {
		p.deduped = true
		size := 1 << bits.Len(uint(2*len(p.pairs)))
		if cap(p.keySeen) < size {
			p.keySeen = make([]uint64, size)
		}
		seen := p.keySeen[:size]
		clear(seen)
		for i := len(p.pairs) - 1; i >= 0; i-- {
			pr := &p.pairs[i]
			if pr.repeats {
				continue
			}
			at := pr.id % uint64(size)
			for seen[at] != 0 && seen[at] != pr.id {
				at = (at + 1) % uint64(size)
			}
			pr.shadowed = seen[at] == pr.id
			seen[at] = pr.id
		}
	}
	return pairs[i].shadowed
}

func (pr *pair) row(resource, set uint64, inHash bool, seen int64) row {
	return row{key: pr.key, str: pr.str, num: pr.num, resourceHash: resource, attrsHash: set, inHash: inHash, seen: seen}
}
