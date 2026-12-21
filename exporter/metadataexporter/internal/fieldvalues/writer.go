// Package fieldvalues writes the field keys of the metadata exporter to
// signoz_metadata.field_keys_v2, and the values of the resource fields to
// signoz_metadata.field_values_sets.
package fieldvalues

import (
	"context"
	"encoding/binary"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/pdata/plog"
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
)

type Settings struct {
	Signal pipeline.Signal
	Conn   driver.Conn
	Logger *zap.Logger
	// Telemetry and ExporterID are for the metrics of the set that holds the
	// resources of the window.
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

	// resources holds the ids of the resources with rows in the window.
	// When a bucket is full it drops its oldest ids, and such a resource is
	// written again.
	resources *timebucketedset.Set
	// fields counts the values of the resource attributes, and takes an
	// attribute over its limit out of the ids.
	fields *resourceFields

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

	// valuesRetryAt is the time in Unix milliseconds before which no values
	// are inserted. A failed insert sets it, so that a server that fails does
	// not get an insert from each push. The pushes in between keep nothing:
	// their resources are written at a later push.
	valuesRetryAt atomic.Int64
}

func New(cfg Config, set Settings) (*Writer, error) {
	return newWriter(set, &clickhouseWriter{conn: set.Conn, signal: set.Signal.String(), asyncTimeout: cfg.AsyncInsertBusyTimeout})
}

func newWriter(set Settings, rows rowWriter) (*Writer, error) {
	// Two buckets: the window, and the next window for the resources that
	// are written ahead. The bucket size is the smallest that the set takes.
	resources, err := timebucketedset.New(valuesWindow, timebucketedset.Config{MaxBuckets: 2, MaxBucketSize: 32 << 20, PreWriteWindow: valuesPreWriteWindow}, set.Telemetry,
		attribute.String("exporter", set.ExporterID),
		attribute.String("signal", set.Signal.String()))
	if err != nil {
		return nil, err
	}
	return &Writer{
		signal:    set.Signal,
		logger:    set.Logger,
		rows:      rows,
		bodyJSON:  set.BodyJSON,
		now:       time.Now,
		keys:      newFieldKeys(),
		resources: resources,
		fields:    &resourceFields{limit: maxResourceFieldValues},
		keysNow:   make(chan struct{}, 1),
		stop:      make(chan struct{}),
	}, nil
}

func (w *Writer) Start() {
	ctx, cancel := context.WithCancel(context.Background())
	w.cancelFlush = cancel
	w.wg.Add(1)
	go w.keysLoop(ctx)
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
	w.resources.Shutdown()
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

func utcDay(t time.Time) uint64 {
	return uint64(t.Unix() / 86400)
}

// WriteLogs records the keys of the logs and writes the resources that are
// new in the window. It does not wait for the insert of the keys. It waits
// for the insert of the resources, which only a push with a new resource
// has. A failed insert is not an error of the push.
func (w *Writer) WriteLogs(ctx context.Context, ld plog.Logs) {
	keys := keysPool.Get().(*[]fieldKey)
	defer putKeys(keys)
	*keys = appendLogKeys(*keys, ld, w.bodyJSON)
	w.see(*keys)

	resources := w.newResourceRows()
	rls := ld.ResourceLogs()
	for i := 0; i < rls.Len(); i++ {
		resources.add(rls.At(i).Resource().Attributes(), false)
	}
	w.writeResources(ctx, resources)
}

// WriteTraces records the keys of the traces and writes the resources that
// are new in the window, as WriteLogs does.
func (w *Writer) WriteTraces(ctx context.Context, td ptrace.Traces) {
	keys := keysPool.Get().(*[]fieldKey)
	defer putKeys(keys)
	*keys = appendTraceKeys(*keys, td)
	w.see(*keys)

	resources := w.newResourceRows()
	rss := td.ResourceSpans()
	for i := 0; i < rss.Len(); i++ {
		resources.add(rss.At(i).Resource().Attributes(), true)
	}
	w.writeResources(ctx, resources)
}

func (w *Writer) newResourceRows() *resourceRows {
	t := w.now()
	now := t.UnixMilli()
	return &resourceRows{set: w.resources, fields: w.fields, window: w.resources.BucketStart(now), now: now, day: utcDay(t)}
}

// writeResources inserts the rows of the new resources and waits for the
// server. A resource counts as written only when the insert passes: after a
// failed insert, a later push writes it again. A new resource with no value
// that can be stored has no rows, and counts as written.
func (w *Writer) writeResources(ctx context.Context, r *resourceRows) {
	if len(r.written) == 0 {
		return
	}
	if len(r.rows) > 0 {
		if r.now < w.valuesRetryAt.Load() {
			return
		}
		ctx, cancel := context.WithTimeout(ctx, keysFlushTimeout)
		defer cancel()
		if err := w.rows.writeValues(ctx, r.rows, time.UnixMilli(r.now)); err != nil {
			// The insert can take longer than the retry time, so the time
			// starts at the failure and not at the start of the push.
			w.valuesRetryAt.Store(w.now().UnixMilli() + keysFlushInterval.Milliseconds())
			w.warn("failed to insert field values", zap.Int("rows", len(r.rows)), zap.Error(err))
			return
		}
	}
	w.resources.Apply(func(yield func([]byte, int64) bool) {
		var id [8]byte
		for hash, window := range r.written {
			binary.LittleEndian.PutUint64(id[:], hash)
			if !yield(id[:], window) {
				return
			}
		}
	})
}

func (w *Writer) see(keys []fieldKey) {
	w.mu.Lock()
	w.keys.rotate(utcDay(w.now()))
	for _, k := range keys {
		w.keys.see(k)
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
