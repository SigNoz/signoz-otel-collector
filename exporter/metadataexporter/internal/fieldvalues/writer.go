// Package fieldvalues writes the field keys of the metadata exporter to
// signoz_metadata.field_keys_v2.
package fieldvalues

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/ptrace"
	"go.opentelemetry.io/collector/pipeline"
	"go.uber.org/zap"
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

// Settings are what the metadata exporter gives the writer.
type Settings struct {
	Signal    pipeline.Signal
	Conn      driver.Conn
	Logger    *zap.Logger
	Telemetry component.TelemetrySettings
	// BodyJSON enables the keys of JSON log bodies, or is nil.
	BodyJSON *BodyJSONLimits
}

// Writer writes the field keys of one signal.
type Writer struct {
	signal   pipeline.Signal
	logger   *zap.Logger
	rows     rowWriter
	bodyJSON *BodyJSONLimits
	tel      *telemetry
	now      func() time.Time

	mu   sync.Mutex
	keys *fieldKeys

	keysNow  chan struct{}
	stop     chan struct{}
	stopOnce sync.Once
	// cancelFlush stops a flush of the loop that waits for the server, so
	// that the last flush is not late.
	cancelFlush context.CancelFunc
	wg          sync.WaitGroup

	// lastWarn limits the warnings of failed inserts to one per warnInterval,
	// so a missing table cannot flood the log. Telemetry counts every failure.
	lastWarn atomic.Int64
}

func New(cfg Config, set Settings) (*Writer, error) {
	tel, err := newTelemetry(set.Telemetry, set.Signal.String(), cfg.Source)
	if err != nil {
		return nil, err
	}
	rows := &clickhouseWriter{conn: set.Conn, signal: set.Signal.String(), source: cfg.Source, asyncTimeout: cfg.AsyncInsertBusyTimeout}
	return newWriter(set, rows, tel), nil
}

func newWriter(set Settings, rows rowWriter, tel *telemetry) *Writer {
	return &Writer{
		signal:   set.Signal,
		logger:   set.Logger,
		rows:     rows,
		bodyJSON: set.BodyJSON,
		tel:      tel,
		now:      time.Now,
		keys:     newFieldKeys(),
		keysNow:  make(chan struct{}, 1),
		stop:     make(chan struct{}),
	}
}

// Start begins the inserts of the keys.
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
	w.tel.builder.Shutdown()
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
		w.tel.builder.MetadataexporterFieldKeyNotQueued.Add(ctx, int64(notQueued), w.tel.attrs)
	}
	for len(keys) > 0 {
		n := min(len(keys), keysInsertRows)
		if err := w.rows.writeKeys(ctx, keys[:n], now); err != nil {
			w.tel.builder.MetadataexporterFieldKeyInsertErrors.Add(ctx, 1, w.tel.attrs)
			w.warn("failed to insert field keys", zap.Int("keys", len(keys)), zap.Error(err))
			break
		}
		w.tel.builder.MetadataexporterFieldKeyWrites.Add(ctx, int64(n), w.tel.attrs)
		w.mu.Lock()
		w.keys.confirm(ids[:n], day)
		w.mu.Unlock()
		ids, keys = ids[n:], keys[n:]
	}
	w.mu.Lock()
	w.tel.keysKnown.Store(int64(len(w.keys.known)))
	w.tel.keysPending.Store(int64(len(w.keys.pending)))
	w.mu.Unlock()
}

func utcDay(t time.Time) uint64 {
	return uint64(t.Unix() / 86400)
}

// WriteLogs records the keys of the logs. It does not wait for the insert,
// so the metadata never holds up the export of the data.
func (w *Writer) WriteLogs(ld plog.Logs) {
	keys := keysPool.Get().(*[]fieldKey)
	defer putKeys(keys)
	*keys = appendLogKeys(*keys, ld, w.bodyJSON)
	w.see(*keys)
}

// WriteTraces records the keys of the traces. It does not wait for the
// insert.
func (w *Writer) WriteTraces(td ptrace.Traces) {
	keys := keysPool.Get().(*[]fieldKey)
	defer putKeys(keys)
	*keys = appendTraceKeys(*keys, td)
	w.see(*keys)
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
