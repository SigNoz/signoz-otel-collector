package signoztemplateminerexporter

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/SigNoz/baseplate.go/drain3miner"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.uber.org/zap"

	"github.com/SigNoz/signoz-otel-collector/constants"
	"github.com/SigNoz/signoz-otel-collector/utils/fingerprint"
)

const (
	bucketSeconds   = 1800
	kindCanonical   = "canonical"
	kindProvisional = "provisional"
	stepTimeout     = time.Minute
	startTimeout    = 30 * time.Second
	maxReplay       = 360
	// maxReady caps the rows kept while ClickHouse is unreachable, about 100 B each.
	maxReady = 500_000
)

type miners struct {
	canon drain3miner.Miner
	local drain3miner.Miner
}

type snapshotRow struct {
	window uint64
	state  []byte
}

type heldLine struct {
	logID       string
	line        string
	fingerprint string
	ts          uint64
	seq         uint64
	provID      uint64
}

// consumeLogs runs concurrently; every other method runs on the sync loop.
type reconciler struct {
	cfg       *Config
	logger    *zap.Logger
	store     store
	instance  string
	windowSec int64
	graceSec  int64

	miners atomic.Pointer[miners]

	mu      sync.Mutex
	pending []record
	held    []heldLine
	ready   []mapRow
	dropped int
	seq     uint64

	bootstrapped bool
	needPublish  bool
	outPatterns  []patternRow
	outChanges   map[uint64]changeRow
	outSnapshot  *snapshotRow
	canon        drain3miner.Miner
	canonWindow  uint64
	canonIDs     map[uint64]struct{}
	forward      map[uint64]uint64
	reverse      map[uint64][]uint64
	bounds       map[uint64]uint64
	unbound      []uint64
	lastBucket   uint64

	cancel context.CancelFunc
	done   chan struct{}
}

func newReconciler(cfg *Config, logger *zap.Logger, st store) (*reconciler, error) {
	instance := cfg.Instance
	if instance == "" {
		host, err := os.Hostname()
		if err != nil {
			return nil, fmt.Errorf("read hostname: %w", err)
		}
		instance = host
	}
	r := &reconciler{
		cfg:        cfg,
		logger:     logger,
		store:      st,
		instance:   instance,
		windowSec:  int64(cfg.Window / time.Second),
		graceSec:   int64(cfg.Grace / time.Second),
		bounds:     map[uint64]uint64{},
		outChanges: map[uint64]changeRow{},
	}
	canon, err := r.newMiner()
	if err != nil {
		return nil, err
	}
	local, err := r.newMiner()
	if err != nil {
		return nil, err
	}
	r.miners.Store(&miners{canon: canon, local: local})
	return r, nil
}

func (r *reconciler) newMiner() (drain3miner.Miner, error) {
	return drain3miner.New(r.cfg.minerConfig())
}

// consumeLogs never fails: pattern rows are written by the sync loop, so an
// error here would only make the pipeline redeliver logs already exported.
func (r *reconciler) consumeLogs(_ context.Context, ld plog.Logs) error {
	m := r.miners.Load()
	now := time.Now()
	var ready []mapRow
	rls := ld.ResourceLogs()
	for i := 0; i < rls.Len(); i++ {
		fp := fingerprint.CalculateFingerprint(rls.At(i).Resource().Attributes().AsRaw(), fingerprint.ResourceHierarchy())
		sls := rls.At(i).ScopeLogs()
		for j := 0; j < sls.Len(); j++ {
			lrs := sls.At(j).LogRecords()
			for k := 0; k < lrs.Len(); k++ {
				if row, ok := r.consumeRecord(m, lrs.At(k), fp, now); ok {
					ready = append(ready, row)
				}
			}
		}
	}
	if len(ready) > 0 {
		r.mu.Lock()
		r.addReady(ready)
		r.mu.Unlock()
	}
	return nil
}

// addReady drops the rows over maxReady: their logs get no pattern. Callers hold mu.
func (r *reconciler) addReady(rows []mapRow) {
	n := min(len(rows), max(0, maxReady-len(r.ready)))
	r.ready = append(r.ready, rows[:n]...)
	r.dropped += len(rows) - n
}

// consumeRecord returns the line's map row when its pattern is known now.
// A held line gets its row when its window closes; a line without a log ID
// is mined but gets no row.
func (r *reconciler) consumeRecord(m *miners, lr plog.LogRecord, fp string, now time.Time) (mapRow, bool) {
	msg := message(lr.Body())
	ts := recordTime(lr, now)
	id := logID(lr)
	if p, ok := m.canon.Match(msg); ok {
		return newMapRow(id, fp, ts, p.ID), id != ""
	}
	p, change := m.local.Process(msg)
	if r.hold(heldLine{logID: id, line: msg, fingerprint: fp, ts: ts, provID: p.ID}, change != nil) {
		return mapRow{}, false
	}
	return newMapRow(id, fp, ts, p.ID), id != ""
}

func (r *reconciler) hold(h heldLine, changed bool) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if changed {
		r.pending = append(r.pending, record{ts: int64(h.ts), line: h.line, provID: h.provID})
	}
	if h.logID == "" || len(r.held) >= r.cfg.MaxHeld {
		return false
	}
	h.seq = r.seq
	r.held = append(r.held, h)
	return true
}

// start syncs once before logs arrive, so known patterns are not learned again.
func (r *reconciler) start(ctx context.Context, _ component.Host) error {
	if r.store == nil {
		st, err := newClickhouseStore(r.cfg.DSN, r.cfg.Database, r.cfg.Window)
		if err != nil {
			return err
		}
		r.store = st
	}
	startCtx, cancelStart := context.WithTimeout(ctx, startTimeout)
	if err := r.step(startCtx); err != nil {
		r.logger.Warn("template miner first sync failed, retrying in the background", zap.Error(err))
	}
	cancelStart()
	loopCtx, cancel := context.WithCancel(context.Background())
	r.cancel = cancel
	r.done = make(chan struct{})
	go r.loop(loopCtx)
	return nil
}

func (r *reconciler) loop(ctx context.Context) {
	defer close(r.done)
	ticker := time.NewTicker(r.cfg.Window)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			stepCtx, cancel := context.WithTimeout(ctx, max(r.cfg.Window, stepTimeout))
			if err := r.step(stepCtx); err != nil {
				r.logger.Warn("template miner sync failed", zap.Error(err))
			}
			cancel()
		}
	}
}

func (r *reconciler) shutdown(ctx context.Context) error {
	if r.cancel == nil {
		return nil
	}
	r.cancel()
	<-r.done
	if err := r.flushOnShutdown(ctx); err != nil {
		r.logger.Warn("template miner final flush failed", zap.Error(err))
	}
	return r.store.close()
}

// flushOnShutdown inserts pending records and rows, and maps the held lines
// to their provisional patterns, resolved as far as the known changes allow.
func (r *reconciler) flushOnShutdown(ctx context.Context) error {
	r.mu.Lock()
	recs, held, rows := r.pending, r.held, r.ready
	r.pending, r.held, r.ready = nil, nil, nil
	r.mu.Unlock()
	for _, h := range held {
		rows = append(rows, newMapRow(h.logID, h.fingerprint, h.ts, r.resolve(h.provID)))
	}
	return errors.Join(
		r.store.insertRecords(ctx, r.instance, recs),
		r.store.insertMap(ctx, rows),
	)
}

func (r *reconciler) step(ctx context.Context) error {
	now, err := r.flush(ctx)
	if err != nil {
		return err
	}
	if err := r.writeReady(ctx); err != nil {
		return err
	}
	closable, ok := r.closable(now)
	if !r.bootstrapped {
		if err := r.bootstrap(ctx, closable, ok); err != nil {
			return err
		}
	}
	if ok && closable > r.canonWindow {
		if err := r.replay(ctx, r.canonWindow+1, min(closable, r.canonWindow+maxReplay)); err != nil {
			return err
		}
	}
	if err := r.writeOutputs(ctx); err != nil {
		return err
	}
	if err := r.release(ctx); err != nil {
		return err
	}
	return r.writeBucketPatterns(ctx, now)
}

// flush inserts the pending records and returns the server time after the
// insert. Every record of the flushed sequence is then in a window at or
// before that time's window. The insert must end well within the grace: a
// record that shows up after its window closed is replayed by some collectors
// only.
func (r *reconciler) flush(ctx context.Context) (time.Time, error) {
	r.mu.Lock()
	recs := r.pending
	r.pending = nil
	seq := r.seq
	r.seq++
	r.mu.Unlock()
	r.unbound = append(r.unbound, seq)
	insertCtx, cancel := context.WithTimeout(ctx, r.cfg.Grace/2)
	err := r.store.insertRecords(insertCtx, r.instance, recs)
	cancel()
	if err != nil {
		r.mu.Lock()
		r.pending = append(recs, r.pending...)
		r.mu.Unlock()
		return time.Time{}, err
	}
	now, err := r.store.now(ctx)
	if err != nil {
		return time.Time{}, err
	}
	bound := uint64(now.Unix() / r.windowSec)
	for _, s := range r.unbound {
		r.bounds[s] = bound
	}
	r.unbound = r.unbound[:0]
	return now, nil
}

func (r *reconciler) writeReady(ctx context.Context) error {
	r.mu.Lock()
	rows, dropped := r.ready, r.dropped
	r.ready, r.dropped = nil, 0
	r.mu.Unlock()
	if dropped > 0 {
		r.logger.Warn("dropped log pattern rows, clickhouse is behind", zap.Int("rows", dropped))
	}
	if err := r.store.insertMap(ctx, rows); err != nil {
		r.mu.Lock()
		newer := r.ready
		r.ready = rows
		r.addReady(newer)
		r.mu.Unlock()
		return err
	}
	return nil
}

// closable returns the last window whose end plus grace has passed.
func (r *reconciler) closable(now time.Time) (uint64, bool) {
	t := now.Unix() - r.graceSec
	if t < r.windowSec {
		return 0, false
	}
	return uint64(t/r.windowSec) - 1, true
}

func (r *reconciler) bootstrap(ctx context.Context, closable uint64, ok bool) error {
	canon, err := r.newMiner()
	if err != nil {
		return err
	}
	window := closable
	if ok {
		w, state, found, err := r.store.latestSnapshot(ctx, closable)
		if err != nil {
			return err
		}
		if found {
			if err := canon.LoadState(state); err != nil {
				return fmt.Errorf("load snapshot %d: %w", w, err)
			}
			window = w
		} else {
			first, hasRecords, err := r.store.firstWindow(ctx)
			if err != nil {
				return err
			}
			if hasRecords && first > 0 {
				window = first - 1
			}
		}
	}
	changes, err := r.store.latestChanges(ctx)
	if err != nil {
		return err
	}
	r.canon = canon
	r.canonWindow = window
	r.canonIDs = map[uint64]struct{}{}
	for _, p := range canon.Patterns() {
		r.canonIDs[p.ID] = struct{}{}
	}
	r.forward = map[uint64]uint64{}
	r.reverse = map[uint64][]uint64{}
	for from, to := range changes {
		if from != to {
			r.setForward(from, to)
		}
	}
	r.bootstrapped = true
	r.needPublish = true
	return nil
}

// replay applies the records of windows from..to to the canonical miner and
// queues its rows for writeOutputs.
func (r *reconciler) replay(ctx context.Context, from, to uint64) error {
	recs, err := r.store.windowRecords(ctx, from, to)
	if err != nil {
		return err
	}
	for _, rec := range recs {
		q, change := r.canon.Process(rec.line)
		if change != nil {
			r.outPatterns = append(r.outPatterns, patternRow{bucket: bucket(int64(rec.window) * r.windowSec), id: q.ID, template: q.Template})
			r.goLive(q.ID)
			if change.From != 0 {
				delete(r.canonIDs, change.From)
				r.link(change.From, q.ID, kindCanonical)
			}
		}
		if _, live := r.canonIDs[rec.provID]; !live && rec.provID != q.ID {
			r.link(rec.provID, q.ID, kindProvisional)
		}
	}
	r.canonWindow = to
	if len(recs) > 0 {
		r.needPublish = true
	}
	every := uint64(r.cfg.SnapshotEvery)
	if (from-1)/every != to/every {
		state, err := r.canon.State()
		if err != nil {
			return err
		}
		r.outSnapshot = &snapshotRow{window: to, state: state}
	}
	return nil
}

// writeOutputs writes the queued rows, versioning change rows by the
// canonical window, then publishes the canonical miner.
func (r *reconciler) writeOutputs(ctx context.Context) error {
	if err := r.store.insertPatterns(ctx, r.outPatterns); err != nil {
		return err
	}
	r.outPatterns = nil
	rows := make([]changeRow, 0, len(r.outChanges))
	for _, c := range r.outChanges {
		c.window = r.canonWindow
		rows = append(rows, c)
	}
	if err := r.store.insertChanges(ctx, rows); err != nil {
		return err
	}
	clear(r.outChanges)
	if r.outSnapshot != nil {
		if err := r.store.insertSnapshot(ctx, r.outSnapshot.window, r.outSnapshot.state); err != nil {
			return err
		}
		r.outSnapshot = nil
	}
	if !r.needPublish {
		return nil
	}
	if err := r.publish(ctx); err != nil {
		return err
	}
	r.needPublish = false
	return nil
}

// goLive makes id a canonical pattern of its own again when an earlier
// change pointed it elsewhere.
func (r *reconciler) goLive(id uint64) {
	r.canonIDs[id] = struct{}{}
	old, ok := r.forward[id]
	if !ok {
		return
	}
	r.removeReverse(old, id)
	delete(r.forward, id)
	r.outChanges[id] = changeRow{from: id, to: id, kind: kindCanonical}
}

// link points from, and every ID already pointing at from, to the pattern
// to resolves to, so every chain stays one hop long.
func (r *reconciler) link(from, to uint64, kind string) {
	to = r.resolve(to)
	if from == to {
		return
	}
	r.setForward(from, to)
	r.outChanges[from] = changeRow{from: from, to: to, kind: kind}
	moved := r.reverse[from]
	delete(r.reverse, from)
	for _, k := range moved {
		r.forward[k] = to
		r.outChanges[k] = changeRow{from: k, to: to, kind: kindCanonical}
	}
	r.reverse[to] = append(r.reverse[to], moved...)
}

func (r *reconciler) setForward(from, to uint64) {
	if old, ok := r.forward[from]; ok {
		r.removeReverse(old, from)
	}
	r.forward[from] = to
	r.reverse[to] = append(r.reverse[to], from)
}

func (r *reconciler) removeReverse(to, from uint64) {
	ids := r.reverse[to]
	for i, id := range ids {
		if id == from {
			ids[i] = ids[len(ids)-1]
			ids = ids[:len(ids)-1]
			break
		}
	}
	if len(ids) == 0 {
		delete(r.reverse, to)
		return
	}
	r.reverse[to] = ids
}

func (r *reconciler) resolve(id uint64) uint64 {
	if to, ok := r.forward[id]; ok {
		return to
	}
	return id
}

// publish swaps in a copy of the canonical miner and a local miner made of
// the canonical patterns plus this collector's records of open windows.
func (r *reconciler) publish(ctx context.Context) error {
	state, err := r.canon.State()
	if err != nil {
		return err
	}
	canon, err := r.newMiner()
	if err != nil {
		return err
	}
	if err := canon.LoadState(state); err != nil {
		return err
	}
	local, err := r.newMiner()
	if err != nil {
		return err
	}
	if err := local.LoadState(state); err != nil {
		return err
	}
	own, err := r.store.ownRecords(ctx, r.instance, r.canonWindow)
	if err != nil {
		return err
	}
	for _, line := range own {
		local.Process(line)
	}
	r.mu.Lock()
	for _, rec := range r.pending {
		local.Process(rec.line)
	}
	r.miners.Store(&miners{canon: canon, local: local})
	r.mu.Unlock()
	return nil
}

// release maps the held lines whose records are all in closed windows to
// the canonical pattern they match, or else to their resolved provisional
// pattern.
func (r *reconciler) release(ctx context.Context) error {
	canon := r.miners.Load().canon
	r.mu.Lock()
	var out []heldLine
	keep := r.held[:0]
	for _, h := range r.held {
		if b, ok := r.bounds[h.seq]; ok && b <= r.canonWindow {
			out = append(out, h)
		} else {
			keep = append(keep, h)
		}
	}
	r.held = keep
	r.mu.Unlock()
	rows := make([]mapRow, len(out))
	for i, h := range out {
		id := r.resolve(h.provID)
		if p, ok := canon.Match(h.line); ok {
			id = p.ID
		}
		rows[i] = newMapRow(h.logID, h.fingerprint, h.ts, id)
	}
	if err := r.store.insertMap(ctx, rows); err != nil {
		r.mu.Lock()
		r.held = append(out, r.held...)
		r.mu.Unlock()
		return err
	}
	for seq, b := range r.bounds {
		if b <= r.canonWindow {
			delete(r.bounds, seq)
		}
	}
	return nil
}

// writeBucketPatterns writes every canonical pattern once per 30-minute bucket.
func (r *reconciler) writeBucketPatterns(ctx context.Context, now time.Time) error {
	b := bucket(now.Unix())
	if b == r.lastBucket {
		return nil
	}
	patterns := r.miners.Load().canon.Patterns()
	rows := make([]patternRow, len(patterns))
	for i, p := range patterns {
		rows[i] = patternRow{bucket: b, id: p.ID, template: p.Template}
	}
	if err := r.store.insertPatterns(ctx, rows); err != nil {
		return err
	}
	r.lastBucket = b
	return nil
}

func newMapRow(logID, fp string, ts, patternID uint64) mapRow {
	return mapRow{bucket: bucket(int64(ts / uint64(time.Second))), fingerprint: fp, ts: ts, logID: logID, patternID: patternID}
}

func bucket(unixSeconds int64) uint64 {
	return uint64(unixSeconds / bucketSeconds * bucketSeconds)
}

func logID(lr plog.LogRecord) string {
	if v, ok := lr.Attributes().Get(constants.LogIDAttributeKey); ok {
		return v.Str()
	}
	return ""
}

// recordTime is the log's timestamp in nanoseconds, chosen as the logs
// exporter chooses it.
func recordTime(lr plog.LogRecord, now time.Time) uint64 {
	for _, ts := range []pcommon.Timestamp{lr.Timestamp(), lr.ObservedTimestamp()} {
		if ts != 0 {
			return uint64(ts)
		}
	}
	return uint64(now.UnixNano())
}

func message(body pcommon.Value) string {
	switch body.Type() {
	case pcommon.ValueTypeStr:
		return body.Str()
	case pcommon.ValueTypeMap:
		if v, ok := body.Map().Get("message"); ok {
			return v.AsString()
		}
	}
	return body.AsString()
}
