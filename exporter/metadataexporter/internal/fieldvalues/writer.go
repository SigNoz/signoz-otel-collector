// Package fieldvalues writes the field keys of the metadata exporter to
// signoz_metadata.field_keys_v2, and the values of the fields of resources
// and records to signoz_metadata.field_values_sets.
package fieldvalues

import (
	"context"
	"encoding/binary"
	"math/rand/v2"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/pdata/ptrace"
	"go.opentelemetry.io/collector/pipeline"
	"go.opentelemetry.io/otel/attribute"
	"go.uber.org/zap"

	"github.com/SigNoz/signoz-otel-collector/pkg/timebucketedset"
)

const (
	// keysFlushInterval is the longest time from the first record of a new
	// key to its insert.
	keysFlushInterval = 15 * time.Second
	keysFlushTimeout  = 30 * time.Second
	// keysStopTimeout bounds the last insert of keys, so a slow server does
	// not hold up the stop of the collector.
	keysStopTimeout = 5 * time.Second
	warnInterval    = time.Minute
	// overLimitDays is the count of UTC days, with the day of the row, for
	// which a field with a row in field_days_over_limit is out on a
	// collector that starts. A field that is over its limit only on the
	// work days of a week stays out over the other days.
	overLimitDays = 7
	// overLimitInterval is the time between two reads of the rows. Until
	// its read, a collector has only its own count of a field.
	overLimitInterval = 5 * time.Minute
	// overLimitStartTimeout bounds the read at the start, so a slow server
	// does not hold up the start of the collector.
	overLimitStartTimeout = 5 * time.Second
	// minIDSetBytes is the smallest size that the set of the ids of a
	// window takes, and the default for logs and for traces. It holds about
	// 2.8 million ids of idBytes each.
	minIDSetBytes = 32 << 20
	// idBytes is what an id takes of the set: its 8 bytes and 4 of the set.
	idBytes = 12
	// defaultMetricsIDSetBytes is that size for metrics, which have an id
	// for each series. It is the size of one bucket of the set of series
	// of the metrics exporter, and holds about 22 million ids.
	defaultMetricsIDSetBytes = 256 << 20
)

type Settings struct {
	Signal pipeline.Signal
	Conn   driver.Conn
	Logger *zap.Logger
	// Telemetry and ExporterID are for the metrics of the set that holds the
	// ids of the window.
	Telemetry  component.TelemetrySettings
	ExporterID string
	// BodyJSON enables the keys of JSON log bodies, or is nil.
	BodyJSON *BodyJSONLimits
}

type Writer struct {
	signal   pipeline.Signal
	logger   *zap.Logger
	rows     rowWriter
	bodyJSON *BodyJSONLimits
	now      func() time.Time

	mu   sync.Mutex
	keys *fieldKeys

	// ids holds the ids with rows in the window: those of resources, of
	// sets, and of pairs outside the hash of a set. When a bucket is full it
	// drops its oldest ids, and their rows are written again.
	ids *timebucketedset.Set
	// fields counts the values of the resource attributes, and takes an
	// attribute over its limit out of the ids. records does the same for
	// the fields of the records and the hash of a set.
	fields  *resourceFields
	records *recordFields
	// sets counts the new sets of each resource in the day, up to maxSets.
	sets    atomic.Pointer[setCounts]
	maxSets uint32
	// maxIDs is the count of ids of a window of metrics above which a
	// series, or a metric of a resource, that is new has no rows: four
	// fifths of what the set holds, because the parts of the set do not
	// fill at the same rate. The count has all ids of the window, also
	// those of resources. It is 0 for the other signals, which have no such
	// bound. idsIn counts the ids of each window.
	maxIDs int
	idsMu  sync.Mutex
	idsIn  map[int64]int

	// passed holds the fields that passed their limit by the count of this
	// collector, until their rows are in field_days_over_limit. A push
	// whose insert fails gives the row of a resource attribute of a metric
	// again at its next try, so a field and a day are here one time.
	passedMu sync.Mutex
	passed   map[overField]struct{}

	keysNow  chan struct{}
	stop     chan struct{}
	stopOnce sync.Once
	// cancelFlush stops a flush of the loop that waits for the server, so
	// that the last flush is not late.
	cancelFlush context.CancelFunc
	wg          sync.WaitGroup

	// lastWarn limits the warnings of failed inserts to one per warnInterval,
	// so a missing table cannot flood the log.
	lastWarn atomic.Int64

	// confirmMu makes one step of the check of what a push counted and the
	// mark of its ids. Without it, two pushes with the same new set, whose
	// inserts end together, both keep the place of the set in the count.
	confirmMu sync.Mutex

	// valuesRetryAt is the time in Unix milliseconds before which no values
	// are inserted. A failed insert sets it, so that a server that fails does
	// not get an insert from each push. The pushes in between record their
	// keys only: their resources and sets are written at a later push.
	valuesRetryAt atomic.Int64
}

func New(cfg Config, set Settings) (*Writer, error) {
	return newWriter(cfg, set, &clickhouseWriter{conn: set.Conn, signal: set.Signal.String(), asyncTimeout: cfg.AsyncInsertBusyTimeout})
}

func newWriter(cfg Config, set Settings, rows rowWriter) (*Writer, error) {
	setBytes := cfg.LogsIDSetBytes
	switch set.Signal {
	case pipeline.SignalTraces:
		setBytes = cfg.TracesIDSetBytes
	case pipeline.SignalMetrics:
		setBytes = cfg.MetricsIDSetBytes
	}
	// Two buckets: the window, and the next window for the ids that are
	// written ahead.
	ids, err := timebucketedset.New(valuesWindow, timebucketedset.Config{MaxBuckets: 2, MaxBucketSize: setBytes, PreWriteWindow: valuesPreWriteWindow}, set.Telemetry,
		attribute.String("exporter", set.ExporterID),
		attribute.String("signal", set.Signal.String()))
	if err != nil {
		return nil, err
	}
	w := &Writer{
		signal:   set.Signal,
		logger:   set.Logger,
		rows:     rows,
		bodyJSON: set.BodyJSON,
		now:      time.Now,
		keys:     newFieldKeys(),
		ids:      ids,
		maxSets:  maxSetsPerResource,
		keysNow:  make(chan struct{}, 1),
		stop:     make(chan struct{}),
	}
	w.fields = &resourceFields{limit: maxResourceFieldValues, passed: w.fieldPassed}
	if set.Signal == pipeline.SignalMetrics {
		w.maxIDs, w.idsIn = setBytes/idBytes*4/5, make(map[int64]int)
		w.records = newRecordFields(maxMetricLabelSetValues, maxMetricLabelSetValues, maxMetricLabelValues, maxCountedMetricLabels, metricValueRegisters, w.fieldPassed)
	} else {
		w.records = newRecordFields(maxRecordFieldValues, maxTopLevelFieldValues, 0, maxCountedRecordFields, recordValueRegisters, w.fieldPassed)
	}
	return w, nil
}

// Start reads the fields over their limit before the first push. Without
// the read, the first pushes write the sets with such a field in their
// hash, and write them again after the read.
func (w *Writer) Start() {
	w.readOverLimit(context.Background(), overLimitStartTimeout, true)
	ctx, cancel := context.WithCancel(context.Background())
	w.cancelFlush = cancel
	w.wg.Add(2)
	go w.keysLoop(ctx)
	go w.overLimitLoop(ctx)
}

// Shutdown inserts the keys that wait and stops the writer.
func (w *Writer) Shutdown() {
	w.stopOnce.Do(func() {
		close(w.stop)
		if w.cancelFlush != nil {
			w.cancelFlush()
		}
	})
	w.wg.Wait()
	w.ids.Shutdown()
}

// keysLoop inserts the keys that wait: at each interval, when many wait, and
// at the stop. It is not on the path of a push: the insert waits for the
// server.
func (w *Writer) keysLoop(ctx context.Context) {
	defer w.wg.Done()
	ticker := time.NewTicker(keysFlushInterval)
	defer ticker.Stop()
	for {
		select {
		case <-w.stop:
			w.flushKeys(context.Background(), keysStopTimeout)
			return
		case <-ticker.C:
		case <-w.keysNow:
		}
		w.flushKeys(ctx, keysFlushTimeout)
	}
}

// flushKeys inserts the keys that wait. A key counts as written only when
// its insert passes; after a failed insert it waits for the next flush.
func (w *Writer) flushKeys(ctx context.Context, timeout time.Duration) {
	w.mu.Lock()
	now := w.now()
	day := utcDay(now)
	w.keys.rotate(day)
	ids, keys := w.keys.take()
	notQueued := w.keys.notQueued
	w.keys.notQueued = 0
	w.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if notQueued > 0 {
		w.warn("the list of field keys that wait for an insert is full", zap.Int("keys_not_queued", notQueued))
	}
	for len(keys) > 0 {
		n := min(len(keys), keysInsertRows)
		if err := w.rows.writeKeys(ctx, keys[:n], now); err != nil {
			w.warn("failed to insert field keys", zap.Int("keys", len(keys)), zap.Error(err))
			break
		}
		w.mu.Lock()
		w.keys.confirm(ids[:n], day)
		w.mu.Unlock()
		ids, keys = ids[n:], keys[n:]
	}
}

// overLimitLoop shares the fields over their limit with the other
// collectors. At each interval it writes the fields that passed their limit
// here, and reads the fields of all collectors.
func (w *Writer) overLimitLoop(ctx context.Context) {
	defer w.wg.Done()
	// The collectors of a deployment start at the same time. A random first
	// wait keeps their reads apart.
	timer := time.NewTimer(rand.N(overLimitInterval))
	defer timer.Stop()
	for {
		select {
		case <-w.stop:
			w.writeOverLimit(context.Background(), keysStopTimeout)
			return
		case <-timer.C:
			w.writeOverLimit(ctx, keysFlushTimeout)
			w.readOverLimit(ctx, keysFlushTimeout, false)
			timer.Reset(overLimitInterval)
		}
	}
}

func (w *Writer) fieldPassed(f overField) {
	w.passedMu.Lock()
	if w.passed == nil {
		w.passed = make(map[overField]struct{})
	}
	w.passed[f] = struct{}{}
	w.passedMu.Unlock()
}

// writeOverLimit inserts the rows of the fields that passed their limit
// here. After a failed insert they wait for the next interval.
func (w *Writer) writeOverLimit(ctx context.Context, timeout time.Duration) {
	w.passedMu.Lock()
	fields := make([]overField, 0, len(w.passed))
	for f := range w.passed {
		fields = append(fields, f)
	}
	w.passed = nil
	w.passedMu.Unlock()
	if len(fields) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if err := w.rows.writeOverLimit(ctx, fields); err != nil {
		w.warn("failed to insert the fields over their limit", zap.Int("fields", len(fields)), zap.Error(err))
		for _, f := range fields {
			w.fieldPassed(f)
		}
	}
}

// readOverLimit takes the fields with a row of one of the last days out, as
// the count of this collector does. It never brings a field back: see
// recordField.out. After a failed read the collector has its own counts.
//
// start is for the read before the first push. A field of logs or traces
// with a row of the day then writes no sample in the day: the collectors
// that ran before this start wrote it. A label of a metric has its row of
// the day long before its sample is full, so it keeps its sample.
func (w *Writer) readOverLimit(ctx context.Context, timeout time.Duration, start bool) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	day := utcDay(w.now())
	fields, err := w.rows.readOverLimit(ctx, day-overLimitDays+1)
	if err != nil {
		w.warn("failed to read the fields over their limit", zap.Error(err))
		return
	}
	// A row of a resource attribute with a metric name is for a reader of
	// the values of the attribute for that metric: see
	// addResourceValuesOfMetric. It must not take the attribute out of the
	// id of a resource. The row of the attribute with no metric name does
	// that, on each collector.
	var resource []string
	records := fields[:0]
	for _, f := range fields {
		switch {
		case f.key.ctx != contextResource:
			records = append(records, f)
		case f.key.metric == "":
			resource = append(resource, f.key.name)
		}
	}
	w.fields.markOver(resource)
	var sampledDay uint64
	if start && w.signal != pipeline.SignalMetrics {
		sampledDay = day
	}
	w.records.markOut(records, sampledDay)
}

func utcDay(t time.Time) uint64 {
	return uint64(t.Unix() / 86400)
}

// WriteLogs records the keys of the logs and writes the resources and the
// sets of record fields that are new in the window. It does not wait for
// the insert of the keys. It waits for the insert of the values, which only
// a push with something new has. A failed insert is not an error of the
// push.
func (w *Writer) WriteLogs(ctx context.Context, ld plog.Logs) {
	p := w.newPush(ctx)
	defer p.release()
	rls := ld.ResourceLogs()
	for i := 0; i < rls.Len(); i++ {
		p.addLogs(rls.At(i))
	}
	w.see(p.keys)
	w.writeRows(ctx, p)
}

// WriteTraces records the keys of the traces and writes what is new in the
// window, as WriteLogs does.
func (w *Writer) WriteTraces(ctx context.Context, td ptrace.Traces) {
	p := w.newPush(ctx)
	defer p.release()
	rss := td.ResourceSpans()
	for i := 0; i < rss.Len(); i++ {
		p.addSpans(rss.At(i))
	}
	w.see(p.keys)
	w.writeRows(ctx, p)
}

// WriteMetrics records the keys of the metrics and writes what is new in
// the window, as WriteLogs does.
func (w *Writer) WriteMetrics(ctx context.Context, md pmetric.Metrics) {
	p := w.newPush(ctx)
	defer p.release()
	rms := md.ResourceMetrics()
	for i := 0; i < rms.Len(); i++ {
		p.addMetrics(rms.At(i))
	}
	w.see(p.keys)
	w.writeRows(ctx, p)
}

func (w *Writer) newPush(ctx context.Context) *push {
	t := w.now()
	now, day := t.UnixMilli(), utcDay(t)
	sets := w.sets.Load()
	for sets == nil || sets.day < day {
		next := &setCounts{day: day}
		if w.sets.CompareAndSwap(sets, next) {
			sets = next
		} else {
			sets = w.sets.Load()
		}
	}
	p := pushPool.Get().(*push)
	p.w, p.ctx = w, ctx
	p.ids, p.sets = w.ids, sets
	p.window, p.now, p.day = w.ids.BucketStart(now), now, day
	p.values = now >= w.valuesRetryAt.Load()
	if w.maxIDs > 0 {
		w.idsMu.Lock()
		for window := range w.idsIn {
			if window < p.window {
				delete(w.idsIn, window)
			}
		}
		p.room = w.maxIDs - w.idsIn[p.window]
		p.roomAhead = w.maxIDs - w.idsIn[p.window+valuesWindow.Milliseconds()]
		w.idsMu.Unlock()
	}
	return p
}

// writeRows inserts the rows of the push and waits for the server. What is
// new in the push counts as written only when the insert passes: after a
// failed insert, a later push writes it again. Something new with no value
// that can be stored has no rows, and counts as written.
func (w *Writer) writeRows(ctx context.Context, p *push) {
	if p.noRoom {
		p.noRoom = false
		w.warn("the set of the ids of the day has no room: a series, or a metric of a resource, that is new has no rows until the next day", zap.Int("ids", w.maxIDs))
	}
	if len(p.written) == 0 {
		return
	}
	var err error
	if len(p.rows) > 0 {
		insertCtx, cancel := context.WithTimeout(ctx, keysFlushTimeout)
		err = w.rows.writeValues(insertCtx, p.rows, time.UnixMilli(p.now))
		cancel()
	}
	// Another push can have the same set or sample value in an insert at
	// the same time. Only the first that passes keeps its place in the
	// count.
	w.confirmMu.Lock()
	var id [8]byte
	notCounted := func(hash uint64) bool {
		if err != nil {
			return true
		}
		binary.LittleEndian.PutUint64(id[:], hash)
		write, _ := p.ids.Plan(id[:], p.window, p.now)
		return !write
	}
	for _, s := range p.newSets {
		if notCounted(s.id) {
			s.count.Add(^uint32(0))
		}
	}
	for _, s := range p.samples {
		if notCounted(s.id) {
			s.field.releaseSample(p.day)
		}
	}
	if err != nil {
		// The insert can take longer than the retry time, so the time
		// starts at the failure and not at the start of the push.
		w.valuesRetryAt.Store(w.now().UnixMilli() + keysFlushInterval.Milliseconds())
		p.values = false
	} else {
		if w.maxIDs > 0 {
			// Another push can have marked an id of this push in the
			// meantime. It is one id of the set.
			w.idsMu.Lock()
			for written := range p.written {
				binary.LittleEndian.PutUint64(id[:], written.id)
				if !w.ids.Has(id[:], written.window) {
					w.idsIn[written.window]++
				}
			}
			w.idsMu.Unlock()
		}
		w.ids.Apply(func(yield func([]byte, int64) bool) {
			for written := range p.written {
				binary.LittleEndian.PutUint64(id[:], written.id)
				if !yield(id[:], written.window) {
					return
				}
			}
		})
	}
	w.confirmMu.Unlock()
	if err != nil {
		w.warn("failed to insert field values", zap.Int("rows", len(p.rows)), zap.Error(err))
	}
	clear(p.rows)
	p.rows = p.rows[:0]
	clear(p.written)
	p.newSets, p.samples = p.newSets[:0], p.samples[:0]
}

func (w *Writer) see(keys []seenKey) {
	w.mu.Lock()
	w.keys.rotate(utcDay(w.now()))
	for _, k := range keys {
		w.keys.see(k.id, k.key)
	}
	manyKeys := len(w.keys.pending) >= keysFlushAt
	w.mu.Unlock()
	if manyKeys {
		select {
		case w.keysNow <- struct{}{}:
		default:
		}
	}
}

func (w *Writer) warn(msg string, fields ...zap.Field) {
	now := time.Now().UnixNano()
	last := w.lastWarn.Load()
	if now-last < int64(warnInterval) || !w.lastWarn.CompareAndSwap(last, now) {
		return
	}
	w.logger.Warn(msg, append(fields, zap.String("signal", w.signal.String()))...)
}
