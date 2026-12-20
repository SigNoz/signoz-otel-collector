package fieldvalues

import "github.com/cespare/xxhash/v2"

const (
	// maxKnownKeys bounds the memory of the keys with a row of today. Past
	// it, a key is written again in each flush in which it is seen. No key
	// is left out.
	maxKnownKeys = 1 << 20
	// maxPendingKeys bounds the keys that wait for an insert. A flush starts
	// at keysFlushAt, so only inserts that fail for a long time fill it. A
	// key past it is counted in notQueued and waits for its next record.
	maxPendingKeys = 1 << 22
	keysFlushAt    = 1 << 16
	// keysInsertRows is the largest insert of keys.
	keysInsertRows = 1 << 17
	// recentKeys is the size of the table that answers most checks of a key
	// with one compare.
	recentKeys = 1 << 15
)

// fieldKeys holds the field keys of one signal. The key list must be
// complete: a key counts as written only after an insert that the server
// confirmed.
type fieldKeys struct {
	day uint64
	// known holds the keys with a confirmed insert on day, and recent a part
	// of them.
	known  map[uint64]struct{}
	recent [recentKeys]uint64
	// pending holds the keys seen with no confirmed insert on day.
	pending map[uint64]fieldKey
	// notQueued counts the keys that pending had no room for.
	notQueued int
}

func newFieldKeys() *fieldKeys {
	return &fieldKeys{known: make(map[uint64]struct{}), pending: make(map[uint64]fieldKey)}
}

// rotate starts a UTC day: each key is written again, which moves its
// last_seen.
func (ks *fieldKeys) rotate(day uint64) {
	if day == ks.day {
		return
	}
	ks.day = day
	clear(ks.known)
	ks.recent = [recentKeys]uint64{}
}

func (ks *fieldKeys) see(k fieldKey) {
	id := mix64(xxhash.Sum64String(k.name) ^ uint64(k.ctx)<<8 ^ uint64(k.dataType))
	// 0 marks an empty place of recent.
	id |= 1 << 63
	slot := &ks.recent[id%recentKeys]
	if *slot == id {
		return
	}
	if _, ok := ks.known[id]; ok {
		*slot = id
		return
	}
	if _, ok := ks.pending[id]; ok {
		return
	}
	if len(ks.pending) >= maxPendingKeys {
		ks.notQueued++
		return
	}
	ks.pending[id] = k
}

// take returns the keys that wait for an insert. They stay pending until
// confirm.
func (ks *fieldKeys) take() (ids []uint64, keys []fieldKey) {
	if len(ks.pending) == 0 {
		return nil, nil
	}
	ids = make([]uint64, 0, len(ks.pending))
	keys = make([]fieldKey, 0, len(ks.pending))
	for id, k := range ks.pending {
		ids = append(ids, id)
		keys = append(keys, k)
	}
	return ids, keys
}

// confirm marks the keys of an insert that the server confirmed on day.
func (ks *fieldKeys) confirm(ids []uint64, day uint64) {
	for _, id := range ids {
		delete(ks.pending, id)
		if day == ks.day && len(ks.known) < maxKnownKeys {
			ks.known[id] = struct{}{}
		}
	}
}

// mix64 is the splitmix64 finalizer. It spreads the bits of its input, so
// that the low bits of the result can pick a place of recent.
func mix64(x uint64) uint64 {
	x ^= x >> 30
	x *= 0xbf58476d1ce4e5b9
	x ^= x >> 27
	x *= 0x94d049bb133111eb
	x ^= x >> 31
	return x
}
