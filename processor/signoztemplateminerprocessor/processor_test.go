package signoztemplateminerprocessor

import (
	"context"
	"errors"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.uber.org/zap"

	"github.com/SigNoz/signoz-otel-collector/constants"
)

type memRecord struct {
	window   uint64
	instance string
	record
}

type memStore struct {
	mu        sync.Mutex
	nowSec    int64
	windowSec int64
	records   []memRecord
	snapshots map[uint64][]byte
	patterns  []patternRow
	changes   map[uint64]changeRow
	mapped    map[string]uint64
}

func newMemStore(nowSec int64) *memStore {
	return &memStore{nowSec: nowSec, windowSec: 10, snapshots: map[uint64][]byte{}, changes: map[uint64]changeRow{}, mapped: map[string]uint64{}}
}

func (s *memStore) advance(seconds int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nowSec += seconds
}

func (s *memStore) createTables(context.Context) error { return nil }

func (s *memStore) now(context.Context) (time.Time, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return time.Unix(s.nowSec, 0), nil
}

func (s *memStore) insertRecords(_ context.Context, instance string, records []record) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range records {
		s.records = append(s.records, memRecord{window: uint64(s.nowSec / s.windowSec), instance: instance, record: r})
	}
	return nil
}

func (s *memStore) sorted(keep func(memRecord) bool) []memRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []memRecord
	for _, r := range s.records {
		if keep(r) {
			out = append(out, r)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].window != out[j].window {
			return out[i].window < out[j].window
		}
		if out[i].ts != out[j].ts {
			return out[i].ts < out[j].ts
		}
		return out[i].line < out[j].line
	})
	return out
}

func (s *memStore) windowRecords(_ context.Context, from, to uint64) ([]windowRecord, error) {
	var out []windowRecord
	for _, r := range s.sorted(func(r memRecord) bool { return r.window >= from && r.window <= to }) {
		out = append(out, windowRecord{window: r.window, line: r.line, provID: r.provID})
	}
	return out, nil
}

func (s *memStore) ownRecords(_ context.Context, instance string, after uint64) ([]string, error) {
	var out []string
	for _, r := range s.sorted(func(r memRecord) bool { return r.window > after && r.instance == instance }) {
		out = append(out, r.line)
	}
	return out, nil
}

func (s *memStore) firstWindow(context.Context) (uint64, bool, error) {
	recs := s.sorted(func(memRecord) bool { return true })
	if len(recs) == 0 {
		return 0, false, nil
	}
	return recs[0].window, true, nil
}

func (s *memStore) latestSnapshot(_ context.Context, upTo uint64) (uint64, []byte, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var best uint64
	found := false
	for w := range s.snapshots {
		if w <= upTo && (!found || w > best) {
			best, found = w, true
		}
	}
	return best, s.snapshots[best], found, nil
}

func (s *memStore) insertSnapshot(_ context.Context, window uint64, state []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.snapshots[window] = state
	return nil
}

func (s *memStore) insertPatterns(_ context.Context, rows []patternRow) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.patterns = append(s.patterns, rows...)
	return nil
}

func (s *memStore) insertChanges(_ context.Context, rows []changeRow) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range rows {
		if old, ok := s.changes[r.from]; !ok || r.window >= old.window {
			s.changes[r.from] = r
		}
	}
	return nil
}

func (s *memStore) latestChanges(context.Context) (map[uint64]uint64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[uint64]uint64, len(s.changes))
	for k, v := range s.changes {
		out[k] = v.to
	}
	return out, nil
}

func (s *memStore) insertMap(_ context.Context, rows []mapRow) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range rows {
		s.mapped[r.logID] = r.patternID
	}
	return nil
}

func (s *memStore) close() error { return nil }

type flakyStore struct {
	*memStore
	failChanges int
}

func (s *flakyStore) insertChanges(ctx context.Context, rows []changeRow) error {
	if s.failChanges > 0 && len(rows) > 0 {
		s.failChanges--
		return errors.New("insert failed")
	}
	return s.memStore.insertChanges(ctx, rows)
}

func liveIDs(t *testing.T, r *reconciler) map[uint64]bool {
	t.Helper()
	ids := map[uint64]bool{}
	for _, p := range r.canon.Patterns() {
		ids[p.ID] = true
	}
	return ids
}

func newTestReconciler(t *testing.T, st store, instance string, mutate func(*Config)) *reconciler {
	t.Helper()
	cfg := createDefaultConfig()
	cfg.Instance = instance
	cfg.SnapshotEvery = 1
	if mutate != nil {
		mutate(cfg)
	}
	require.NoError(t, cfg.Validate())
	r, err := newReconciler(cfg, zap.NewNop(), st)
	require.NoError(t, err)
	return r
}

func logsOf(ts time.Time, bodies ...string) plog.Logs {
	ld := plog.NewLogs()
	lrs := ld.ResourceLogs().AppendEmpty().ScopeLogs().AppendEmpty().LogRecords()
	for i, b := range bodies {
		lr := lrs.AppendEmpty()
		lr.SetTimestamp(pcommon.NewTimestampFromTime(ts.Add(time.Duration(i) * time.Millisecond)))
		lr.Body().SetStr(b)
	}
	return ld
}

type outcome struct {
	patternID   string
	provisional bool
	logID       string
}

func outcomes(ld plog.Logs) []outcome {
	var out []outcome
	lrs := ld.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords()
	for i := 0; i < lrs.Len(); i++ {
		attrs := lrs.At(i).Attributes()
		var o outcome
		if v, ok := attrs.Get(attrPatternID); ok {
			o.patternID = v.Str()
		}
		if v, ok := attrs.Get(attrProvisional); ok {
			o.provisional = v.Bool()
		}
		if v, ok := attrs.Get(constants.LogIDAttributeKey); ok {
			o.logID = v.Str()
		}
		out = append(out, o)
	}
	return out
}

func process(t *testing.T, r *reconciler, ts time.Time, bodies ...string) []outcome {
	t.Helper()
	ld, err := r.processLogs(context.Background(), logsOf(ts, bodies...))
	require.NoError(t, err)
	return outcomes(ld)
}

func steps(t *testing.T, st *memStore, n int, rs ...*reconciler) {
	t.Helper()
	for i := 0; i < n; i++ {
		st.advance(10)
		for _, r := range rs {
			require.NoError(t, r.step(context.Background()))
		}
	}
}

func canonState(t *testing.T, r *reconciler) []byte {
	t.Helper()
	state, err := r.canon.State()
	require.NoError(t, err)
	return state
}

func TestReconcile_TwoInstances_AgreeOnCanonicalPatterns(t *testing.T) {
	st := newMemStore(1_800_000_000)
	a := newTestReconciler(t, st, "a", nil)
	b := newTestReconciler(t, st, "b", nil)
	ts := time.Unix(st.nowSec, 0)

	steps(t, st, 1, a, b)
	heldA := process(t, a, ts, "user 42 logged in from 10.0.0.1")
	heldB := process(t, b, ts.Add(time.Second), "user 7 logged in from 10.0.0.2")
	require.Len(t, heldA, 1)
	require.Len(t, heldB, 1)
	assert.Empty(t, heldA[0].patternID)
	assert.Empty(t, heldB[0].patternID)
	require.NotEmpty(t, heldA[0].logID)
	require.NotEmpty(t, heldB[0].logID)

	steps(t, st, 6, a, b)

	assert.Equal(t, canonState(t, a), canonState(t, b))
	idA, okA := st.mapped[heldA[0].logID]
	idB, okB := st.mapped[heldB[0].logID]
	require.True(t, okA)
	require.True(t, okB)
	assert.Equal(t, idA, idB)

	later := process(t, b, ts.Add(time.Minute), "user 9 logged in from 10.0.0.3")
	require.Len(t, later, 1)
	assert.Equal(t, formatID(idA), later[0].patternID)
	assert.False(t, later[0].provisional)
	assert.Empty(t, later[0].logID)
}

func TestReconcile_HeldLinesOverMaxHeld_KeepProvisionalID(t *testing.T) {
	st := newMemStore(1_800_000_000)
	r := newTestReconciler(t, st, "a", func(c *Config) { c.MaxHeld = 1 })
	ts := time.Unix(st.nowSec, 0)

	got := process(t, r, ts, "disk sda full", "cache miss for key alpha beta")
	require.Len(t, got, 2)
	assert.Empty(t, got[0].patternID)
	assert.NotEmpty(t, got[0].logID)
	assert.NotEmpty(t, got[1].patternID)
	assert.True(t, got[1].provisional)
}

func TestReconcile_Restart_LoadsSameCanonicalTree(t *testing.T) {
	st := newMemStore(1_800_000_000)
	a := newTestReconciler(t, st, "a", nil)
	ts := time.Unix(st.nowSec, 0)

	steps(t, st, 1, a)
	process(t, a, ts, "GET /api/v1/users 200", "GET /api/v1/orders 200", "worker 3 started")
	steps(t, st, 6, a)

	restarted := newTestReconciler(t, st, "a", nil)
	require.NoError(t, restarted.step(context.Background()))
	assert.Equal(t, canonState(t, a), canonState(t, restarted))

	got := process(t, restarted, ts.Add(time.Minute), "GET /api/v1/items 200")
	require.Len(t, got, 1)
	assert.NotEmpty(t, got[0].patternID)
	assert.False(t, got[0].provisional)
}

func TestReconcile_WidenedPattern_ChangesPointToLatest(t *testing.T) {
	st := newMemStore(1_800_000_000)
	a := newTestReconciler(t, st, "a", nil)
	ts := time.Unix(st.nowSec, 0)

	steps(t, st, 1, a)
	first := process(t, a, ts, "job alpha done in 5 ms")
	steps(t, st, 6, a)
	before := st.mapped[first[0].logID]

	process(t, a, ts.Add(time.Minute), "job beta done in 5 ms")
	steps(t, st, 6, a)

	after := a.resolve(before)
	assert.NotEqual(t, before, after)
	assert.Equal(t, after, st.changes[before].to)
	got := process(t, a, ts.Add(2*time.Minute), "job gamma done in 5 ms")
	require.Len(t, got, 1)
	assert.Equal(t, formatID(after), got[0].patternID)
}

func TestConfig_Validate(t *testing.T) {
	testCases := []struct {
		name    string
		mutate  func(*Config)
		wantErr bool
	}{
		{name: "Default_Valid", mutate: func(*Config) {}},
		{name: "EmptyDSN_Invalid", mutate: func(c *Config) { c.DSN = "" }, wantErr: true},
		{name: "SubSecondWindow_Invalid", mutate: func(c *Config) { c.Window = 1500 * time.Millisecond }, wantErr: true},
		{name: "NegativeGrace_Invalid", mutate: func(c *Config) { c.Grace = -time.Second }, wantErr: true},
		{name: "ZeroSnapshotEvery_Invalid", mutate: func(c *Config) { c.SnapshotEvery = 0 }, wantErr: true},
		{name: "ShallowDepth_Invalid", mutate: func(c *Config) { c.Depth = 2 }, wantErr: true},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			cfg := createDefaultConfig()
			testCase.mutate(cfg)
			err := cfg.Validate()
			if testCase.wantErr {
				assert.Error(t, err)
				return
			}
			assert.NoError(t, err)
		})
	}
}

func TestReconcile_FailedChangeInsert_RetriesWithoutDiverging(t *testing.T) {
	st := newMemStore(1_800_000_000)
	flaky := &flakyStore{memStore: st, failChanges: 1}
	a := newTestReconciler(t, st, "a", nil)
	b := newTestReconciler(t, flaky, "b", nil)
	ts := time.Unix(st.nowSec, 0)

	steps(t, st, 1, a)
	require.NoError(t, b.step(context.Background()))
	process(t, a, ts, "task 1 alpha ok", "task 2 alpha ok")
	process(t, b, ts, "task 3 beta ok", "conn 10.0.0.1 closed")

	for i := 0; i < 6; i++ {
		st.advance(10)
		require.NoError(t, a.step(context.Background()))
		_ = b.step(context.Background())
	}
	require.NoError(t, b.step(context.Background()))

	assert.Equal(t, canonState(t, a), canonState(t, b))
	assert.Zero(t, flaky.failChanges)
}

func TestReconcile_WidenedTwiceInOneWindow_ChangesPointToLivePatterns(t *testing.T) {
	st := newMemStore(1_800_000_000)
	a := newTestReconciler(t, st, "a", nil)
	b := newTestReconciler(t, st, "b", nil)
	ts := time.Unix(st.nowSec, 0)

	steps(t, st, 1, a, b)
	process(t, a, ts, "task 1 alpha ok")
	process(t, b, ts.Add(time.Second), "task 2 alpha ok")
	process(t, a, ts.Add(2*time.Second), "task 3 beta ok")
	steps(t, st, 6, a, b)

	live := liveIDs(t, a)
	require.NotEmpty(t, st.changes)
	for from, c := range st.changes {
		assert.True(t, live[c.to], "change %d -> %d points to a dropped pattern", from, c.to)
	}
}
