package signoztemplateminerexporter

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/exporter/exportertest"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.uber.org/zap"

	"github.com/SigNoz/signoz-otel-collector/constants"
	"github.com/SigNoz/signoz-otel-collector/exporter/signoztemplateminerexporter/internal/metadata"
	"github.com/SigNoz/signoz-otel-collector/utils/fingerprint"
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
	rows      map[string]mapRow
}

func newMemStore(nowSec int64) *memStore {
	return &memStore{nowSec: nowSec, windowSec: 10, snapshots: map[uint64][]byte{}, changes: map[uint64]changeRow{}, mapped: map[string]uint64{}, rows: map[string]mapRow{}}
}

func (s *memStore) advance(seconds int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nowSec += seconds
}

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
		s.rows[r.logID] = r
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

var nextLogID atomic.Int64

func logsOf(ts time.Time, bodies ...string) (plog.Logs, []string) {
	ld := plog.NewLogs()
	lrs := ld.ResourceLogs().AppendEmpty().ScopeLogs().AppendEmpty().LogRecords()
	ids := make([]string, len(bodies))
	for i, b := range bodies {
		lr := lrs.AppendEmpty()
		lr.SetTimestamp(pcommon.NewTimestampFromTime(ts.Add(time.Duration(i) * time.Millisecond)))
		lr.Body().SetStr(b)
		ids[i] = fmt.Sprintf("log-%d", nextLogID.Add(1))
		lr.Attributes().PutStr(constants.LogIDAttributeKey, ids[i])
	}
	return ld, ids
}

func process(t *testing.T, r *reconciler, ts time.Time, bodies ...string) []string {
	t.Helper()
	ld, ids := logsOf(ts, bodies...)
	require.NoError(t, r.consumeLogs(context.Background(), ld))
	return ids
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
	steps(t, st, 1, a, b)
	assert.NotContains(t, st.mapped, heldA[0])
	assert.NotContains(t, st.mapped, heldB[0])

	steps(t, st, 5, a, b)

	assert.Equal(t, canonState(t, a), canonState(t, b))
	idA, okA := st.mapped[heldA[0]]
	idB, okB := st.mapped[heldB[0]]
	require.True(t, okA)
	require.True(t, okB)
	assert.Equal(t, idA, idB)

	later := process(t, b, ts.Add(time.Minute), "user 9 logged in from 10.0.0.3")
	steps(t, st, 1, b)
	assert.Equal(t, idA, st.mapped[later[0]])
}

func TestReconcile_HeldLinesOverMaxHeld_MapProvisionalIDAtNextFlush(t *testing.T) {
	st := newMemStore(1_800_000_000)
	r := newTestReconciler(t, st, "a", func(c *Config) { c.MaxHeld = 1 })
	ts := time.Unix(st.nowSec, 0)

	got := process(t, r, ts, "disk sda full", "cache miss for key alpha beta")
	steps(t, st, 1, r)
	assert.NotContains(t, st.mapped, got[0])
	assert.Contains(t, st.mapped, got[1])
}

func TestReconcile_LineWithoutLogID_GetsNoRow(t *testing.T) {
	st := newMemStore(1_800_000_000)
	r := newTestReconciler(t, st, "a", nil)
	ts := time.Unix(st.nowSec, 0)

	ld := plog.NewLogs()
	lr := ld.ResourceLogs().AppendEmpty().ScopeLogs().AppendEmpty().LogRecords().AppendEmpty()
	lr.SetTimestamp(pcommon.NewTimestampFromTime(ts))
	lr.Body().SetStr("no id here")
	require.NoError(t, r.consumeLogs(context.Background(), ld))
	steps(t, st, 6, r)

	assert.Empty(t, st.mapped)
	assert.Equal(t, 0, lr.Attributes().Len())
	assert.NotEmpty(t, r.canon.Patterns())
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
	steps(t, st, 1, restarted)
	assert.Contains(t, liveIDs(t, restarted), st.mapped[got[0]])
}

func TestReconcile_WidenedPattern_ChangesPointToLatest(t *testing.T) {
	st := newMemStore(1_800_000_000)
	a := newTestReconciler(t, st, "a", nil)
	ts := time.Unix(st.nowSec, 0)

	steps(t, st, 1, a)
	first := process(t, a, ts, "job alpha done in 5 ms")
	steps(t, st, 6, a)
	before := st.mapped[first[0]]

	process(t, a, ts.Add(time.Minute), "job beta done in 5 ms")
	steps(t, st, 6, a)

	after := a.resolve(before)
	assert.NotEqual(t, before, after)
	assert.Equal(t, after, st.changes[before].to)
	got := process(t, a, ts.Add(2*time.Minute), "job gamma done in 5 ms")
	steps(t, st, 1, a)
	assert.Equal(t, after, st.mapped[got[0]])
}

func TestReconcile_MapRows_CarryLogTimeAndResourceFingerprint(t *testing.T) {
	st := newMemStore(1_800_000_000)
	a := newTestReconciler(t, st, "a", nil)
	ts := time.Unix(st.nowSec-900, 250)

	steps(t, st, 1, a)
	ld, ids := logsOf(ts, "cache warmed in 12 ms")
	ld.ResourceLogs().At(0).Resource().Attributes().PutStr("service.name", "cart")
	require.NoError(t, a.consumeLogs(context.Background(), ld))
	steps(t, st, 6, a)

	require.Contains(t, st.rows, ids[0])
	row := st.rows[ids[0]]
	assert.Equal(t, uint64(ts.UnixNano()), row.ts)
	assert.Equal(t, uint64(1_799_998_200), row.bucket)
	assert.Equal(t, fingerprint.CalculateFingerprint(map[string]any{"service.name": "cart"}, fingerprint.ResourceHierarchy()), row.fingerprint)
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
		{name: "WindowOtherThanTable_Invalid", mutate: func(c *Config) { c.Window = 20 * time.Second }, wantErr: true},
		{name: "GraceWithinReplicaDelay_Invalid", mutate: func(c *Config) { c.Grace = 10 * time.Second }, wantErr: true},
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

type failingStore struct {
	*memStore
	failRecords bool
	failMap     bool
}

func (s *failingStore) insertRecords(ctx context.Context, instance string, records []record) error {
	if s.failRecords {
		return errors.New("insert failed")
	}
	return s.memStore.insertRecords(ctx, instance, records)
}

func (s *failingStore) insertMap(ctx context.Context, rows []mapRow) error {
	if s.failMap {
		return errors.New("insert failed")
	}
	return s.memStore.insertMap(ctx, rows)
}

func TestReconcile_Start_KnowsCanonicalPatternsBeforeFirstLog(t *testing.T) {
	st := newMemStore(1_800_000_000)
	a := newTestReconciler(t, st, "a", nil)
	ts := time.Unix(st.nowSec, 0)
	steps(t, st, 1, a)
	process(t, a, ts, "user 1 logged in", "user 2 logged in")
	steps(t, st, 6, a)

	b := newTestReconciler(t, st, "b", nil)
	require.NoError(t, b.start(context.Background(), nil))
	t.Cleanup(func() { assert.NoError(t, b.shutdown(context.Background())) })
	process(t, b, ts.Add(time.Minute), "user 3 logged in")

	b.mu.Lock()
	defer b.mu.Unlock()
	assert.Len(t, b.ready, 1)
	assert.Empty(t, b.held)
	assert.Empty(t, b.pending)
}

func TestReconcile_Start_StoreDown_StillStarts(t *testing.T) {
	st := &failingStore{memStore: newMemStore(1_800_000_000), failRecords: true}
	r := newTestReconciler(t, st, "a", nil)
	require.NoError(t, r.start(context.Background(), nil))
	st.failRecords = false
	assert.NoError(t, r.shutdown(context.Background()))
}

func TestReconcile_RowsOverMaxReady_KeepsOldestAndCountsDropped(t *testing.T) {
	st := &failingStore{memStore: newMemStore(1_800_000_000), failMap: true}
	r := newTestReconciler(t, st, "a", nil)
	r.ready = make([]mapRow, maxReady-1)

	r.mu.Lock()
	r.addReady([]mapRow{{logID: "kept"}, {logID: "dropped"}})
	r.mu.Unlock()
	require.Len(t, r.ready, maxReady)
	assert.Equal(t, "kept", r.ready[maxReady-1].logID)
	assert.Equal(t, 1, r.dropped)

	require.Error(t, r.writeReady(context.Background()))
	assert.Len(t, r.ready, maxReady)
}

func TestLogsExporter_QueueFull_DropsWithoutBlockingOrFailing(t *testing.T) {
	st := newMemStore(1_800_000_000)
	r := newTestReconciler(t, st, "a", nil)
	r.cfg.QueueBatchConfig.Get().QueueSize = 4
	exp, err := newLogsExporter(context.Background(), exportertest.NewNopSettings(metadata.Type), r.cfg, r)
	require.NoError(t, err)
	require.NoError(t, exp.Start(context.Background(), componenttest.NewNopHost()))

	r.mu.Lock()
	for i := 0; i < 10; i++ {
		ld, _ := logsOf(time.Unix(st.nowSec, 0), "user 1 logged in", "user 2 logged in")
		assert.NoError(t, exp.ConsumeLogs(context.Background(), ld))
	}
	tooLarge, _ := logsOf(time.Unix(st.nowSec, 0), "a", "b", "c", "d", "e")
	assert.NoError(t, exp.ConsumeLogs(context.Background(), tooLarge))
	r.mu.Unlock()

	require.NoError(t, exp.Shutdown(context.Background()))
	assert.NotEmpty(t, st.rows)
	assert.LessOrEqual(t, len(st.rows), 6)
}
