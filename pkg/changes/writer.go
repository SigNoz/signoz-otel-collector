package changes

import (
	"context"
	"encoding/binary"
	"iter"
	"math/rand/v2"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pipeline"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.uber.org/zap"

	"github.com/SigNoz/signoz-otel-collector/pkg/changes/internal/metadata"
	"github.com/SigNoz/signoz-otel-collector/pkg/timebucketedset"
)

const (
	// detectedWindow is the time in which a detected key is written once.
	detectedWindow = 30 * time.Minute
	warnInterval   = time.Minute
	// seenSetBytes is the smallest size a bucket of the set accepts.
	seenSetBytes = 32 << 20

	capReadInterval     = 5 * time.Minute
	capReadTimeout      = 30 * time.Second
	capReadStartTimeout = 5 * time.Second
)

type Settings struct {
	Signal     pipeline.Signal
	Conn       driver.Conn
	Logger     *zap.Logger
	Telemetry  component.TelemetrySettings
	ExporterID string
}

// Writer writes the rows of one signal to signoz_metadata.changes.
type Writer struct {
	signal    pipeline.Signal
	logger    *zap.Logger
	rows      rowWriter
	keys      LabelKeys
	maxPast   time.Duration
	maxFuture time.Duration
	now       func() time.Time

	// seen holds the detected keys written in the window, by the time of the collector and not of the telemetry: late telemetry would otherwise be written at every push.
	seen *timebucketedset.Set

	versions *versionCap
	stop     chan struct{}
	stopOnce sync.Once
	wg       sync.WaitGroup

	builder     *metadata.TelemetryBuilder
	identifiers metric.MeasurementOption
	written     metric.MeasurementOption
	failed      metric.MeasurementOption

	lastWarn atomic.Int64
}

func NewWriter(cfg Config, set Settings) (*Writer, error) {
	return newWriter(cfg, set, &clickhouseWriter{conn: set.Conn})
}

func newWriter(cfg Config, set Settings, rows rowWriter) (*Writer, error) {
	identifiers := []attribute.KeyValue{
		attribute.String("exporter", set.ExporterID),
		attribute.String("signal", set.Signal.String()),
	}
	builder, err := metadata.NewTelemetryBuilder(set.Telemetry)
	if err != nil {
		return nil, err
	}
	seen, err := timebucketedset.New(
		detectedWindow,
		timebucketedset.Config{MaxBuckets: 2, MaxBucketSize: seenSetBytes},
		set.Telemetry,
		append(identifiers, attribute.String("set", "changes"))...,
	)
	if err != nil {
		builder.Shutdown()
		return nil, err
	}
	withResult := func(result string) metric.MeasurementOption {
		return metric.WithAttributeSet(attribute.NewSet(append(identifiers, attribute.String("result", result))...))
	}
	return &Writer{
		signal:      set.Signal,
		logger:      set.Logger,
		rows:        rows,
		keys:        NewLabelKeys(cfg.ResourceLabelKeys),
		maxPast:     cfg.MaxPast,
		maxFuture:   cfg.MaxFuture,
		now:         time.Now,
		seen:        seen,
		versions:    newVersionCap(cfg.MaxVersionsPerDay),
		stop:        make(chan struct{}),
		builder:     builder,
		identifiers: metric.WithAttributeSet(attribute.NewSet(identifiers...)),
		written:     withResult("written"),
		failed:      withResult("failed"),
	}, nil
}

// Start reads the services at the cap before the first push, then at each interval.
func (w *Writer) Start() {
	w.readCappedServices(capReadStartTimeout)
	w.wg.Add(1)
	go w.capLoop()
}

func (w *Writer) Shutdown() {
	w.stopOnce.Do(func() { close(w.stop) })
	w.wg.Wait()
	w.seen.Shutdown()
	w.builder.Shutdown()
}

func (w *Writer) capLoop() {
	defer w.wg.Done()
	// The collectors of a deployment start together: a random first wait keeps their reads apart.
	timer := time.NewTimer(rand.N(capReadInterval))
	defer timer.Stop()
	for {
		select {
		case <-w.stop:
			return
		case <-timer.C:
			w.readCappedServices(capReadTimeout)
			timer.Reset(capReadInterval)
		}
	}
}

// readCappedServices takes the versions that all collectors together accepted for the services at the cap.
func (w *Writer) readCappedServices(timeout time.Duration) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	nowMilli := w.now().UnixMilli()
	services, err := w.rows.readCappedServices(ctx, w.signal.String(), uint64(nowMilli/dayMilli*dayMilli), w.versions.limit)
	if err != nil {
		w.warn("failed to read the services at the cap of versions", zap.Error(err))
		return
	}
	w.versions.Replace(services, nowMilli)
}

type detectedRow struct {
	labels     Labels
	deployment Deployment
	unixMilli  uint64
	evidence   Evidence
}

// Batch collects the rows of one push.
type Batch struct {
	writer      *Writer
	nowMilli    int64
	bucketStart int64

	mu sync.Mutex
	// detected has a nil row for a key that is already written in the window.
	detected map[uint64]*detectedRow
	pushed   []Row
}

func (w *Writer) NewBatch() *Batch {
	nowMilli := w.now().UnixMilli()
	return &Batch{
		writer:      w,
		nowMilli:    nowMilli,
		bucketStart: w.seen.BucketStart(nowMilli),
		detected:    make(map[uint64]*detectedRow),
	}
}

// AddDetected keeps the earliest sighting of a deployment in the batch.
func (b *Batch) AddDetected(ctx context.Context, resource pcommon.Map, unixMilli uint64, evidence Evidence) {
	deployment, ok := ResolveDeployment(resource, b.writer.signal)
	if !ok {
		return
	}
	hash := HashLabels(resource, deployment, b.writer.keys)

	b.mu.Lock()
	defer b.mu.Unlock()

	row, ok := b.detected[hash]
	if !ok {
		var id [8]byte
		binary.LittleEndian.PutUint64(id[:], hash)
		if write, _ := b.writer.seen.Plan(id[:], b.bucketStart, b.nowMilli); !write {
			b.detected[hash] = nil
			return
		}
		if allowed, first := b.writer.versions.Allow(deployment, b.nowMilli); !allowed {
			b.detected[hash] = nil
			b.writer.builder.ChangesCapRows.Add(ctx, 1, b.writer.identifiers)
			if first {
				b.writer.logger.Warn("service is at the cap of versions of the day, later versions have no row",
					zap.String("signal", b.writer.signal.String()), zap.String("service", deployment.Service), zap.String("environment", deployment.Environment), zap.Int("max_versions_per_day", b.writer.versions.limit))
			}
			return
		}
		b.detected[hash] = &detectedRow{
			labels:     BuildLabels(resource, deployment, b.writer.keys),
			deployment: deployment,
			unixMilli:  unixMilli,
			evidence:   evidence,
		}
		return
	}
	if row != nil && unixMilli < row.unixMilli {
		row.unixMilli, row.evidence = unixMilli, evidence
	}
}

// AddPushed reports false when the resource of the event has no deployment.
func (b *Batch) AddPushed(ctx context.Context, resource pcommon.Map, eventName string, logID string, unixMilli uint64, recordAttributes pcommon.Map) bool {
	deployment, ok := ResolveDeployment(resource, pipeline.SignalLogs)
	if !ok {
		b.writer.builder.ChangesSkipEvents.Add(ctx, 1, b.writer.identifiers)
		return false
	}
	unixMilli, clamped := b.writer.clampUnixMilli(unixMilli, b.nowMilli)
	if clamped {
		b.writer.builder.ChangesClampTimestamps.Add(ctx, 1, b.writer.identifiers)
	}
	row := NewPushedRow(BuildLabels(resource, deployment, b.writer.keys), eventName, logID, unixMilli, recordAttributes)

	b.mu.Lock()
	defer b.mu.Unlock()
	b.pushed = append(b.pushed, row)
	return true
}

func (w *Writer) clampUnixMilli(unixMilli uint64, nowMilli int64) (uint64, bool) {
	oldest, newest := nowMilli-w.maxPast.Milliseconds(), nowMilli+w.maxFuture.Milliseconds()
	if unixMilli < uint64(max(oldest, 0)) || unixMilli > uint64(newest) {
		return uint64(nowMilli), true
	}
	return unixMilli, false
}

// Write inserts the rows of the batch. A failed insert is logged and counted: the detected keys stay unmarked for the next push, and the pushed rows are lost.
func (w *Writer) Write(ctx context.Context, batch *Batch) {
	batch.mu.Lock()
	defer batch.mu.Unlock()

	rows := make([]Row, 0, len(batch.detected)+len(batch.pushed))
	for _, row := range batch.detected {
		if row != nil {
			rows = append(rows, NewDetectedRow(w.signal, row.labels, row.deployment, row.unixMilli, row.evidence))
		}
	}
	detected := len(rows)
	rows = append(rows, batch.pushed...)
	if len(rows) == 0 {
		return
	}

	if err := w.rows.writeRows(ctx, rows); err != nil {
		w.builder.ChangesWriteRows.Add(ctx, int64(len(rows)), w.failed)
		w.warn("failed to insert changes", zap.Int("rows", len(rows)), zap.Int("pushed_rows_lost", len(batch.pushed)), zap.Error(err))
		return
	}
	w.builder.ChangesWriteRows.Add(ctx, int64(len(rows)), w.written)
	w.seen.Apply(detectedIDs(rows[:detected], batch.bucketStart))
}

func detectedIDs(rows []Row, bucketStart int64) iter.Seq2[[]byte, int64] {
	return func(yield func([]byte, int64) bool) {
		var id [8]byte
		for i := range rows {
			binary.LittleEndian.PutUint64(id[:], rows[i].Labels.Hash)
			if !yield(id[:], bucketStart) {
				return
			}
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
