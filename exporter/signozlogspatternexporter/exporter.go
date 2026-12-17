package signozlogspatternexporter

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.uber.org/zap"

	lp "github.com/SigNoz/signoz-otel-collector/pkg/logspattern"
)

const (
	windowSeconds = 10
	flushInterval = time.Second
	flushTimeout  = 30 * time.Second
	// maxRows caps each kind of row waiting while ClickHouse is unreachable;
	// rows over it are dropped, so their logs get no pattern.
	maxRows = 500_000
)

type buffers struct {
	records    []recordRow
	mappings   []mappingRow
	templates  []templateRow
	evolutions []evolutionRow
	snapshots  []snapshotRow
}

// logsExporter writes the processor's rows every second, pending queue
// records first. On shutdown it writes what is left and then the departure
// record the processor sent, so the other collectors map this collector's
// logs still in the queue.
type logsExporter struct {
	cfg      *Config
	logger   *zap.Logger
	store    store
	instance string

	mu        sync.Mutex
	buf       buffers
	dropped   int
	departure *recordRow

	cancel context.CancelFunc
	done   chan struct{}
}

func newExporter(cfg *Config, logger *zap.Logger, st store) (*logsExporter, error) {
	instance := cfg.Instance
	if instance == "" {
		host, err := os.Hostname()
		if err != nil {
			return nil, fmt.Errorf("read hostname: %w", err)
		}
		instance = host
	}
	return &logsExporter{cfg: cfg, logger: logger, store: st, instance: instance}, nil
}

func (e *logsExporter) Capabilities() consumer.Capabilities {
	return consumer.Capabilities{MutatesData: false}
}

func (e *logsExporter) Start(_ context.Context, _ component.Host) error {
	if e.store == nil {
		st, err := newClickhouseStore(e.cfg.DSN, e.cfg.Database)
		if err != nil {
			return err
		}
		e.store = st
	}
	ctx, cancel := context.WithCancel(context.Background())
	e.cancel = cancel
	e.done = make(chan struct{})
	go e.loop(ctx)
	return nil
}

func (e *logsExporter) ConsumeLogs(_ context.Context, ld plog.Logs) error {
	var b buffers
	var departure *recordRow
	rls := ld.ResourceLogs()
	for i := 0; i < rls.Len(); i++ {
		sls := rls.At(i).ScopeLogs()
		for j := 0; j < sls.Len(); j++ {
			if sls.At(j).Scope().Name() != lp.ScopeOut {
				continue
			}
			lrs := sls.At(j).LogRecords()
			for k := 0; k < lrs.Len(); k++ {
				lr := lrs.At(k)
				if lp.Str(lr, lp.AttrKind) == lp.KindDeparture {
					departure = &recordRow{
						ts:       lp.Uint(lr, lp.AttrWindow) * windowSeconds * uint64(time.Second),
						instance: lp.Str(lr, lp.AttrInstance),
						kind:     lp.KindDeparture,
					}
					continue
				}
				addRow(&b, lr)
			}
		}
	}
	e.mu.Lock()
	e.add(b)
	if departure != nil {
		e.departure = departure
	}
	e.mu.Unlock()
	return nil
}

func addRow(b *buffers, lr plog.LogRecord) {
	switch lp.Str(lr, lp.AttrKind) {
	case lp.KindMapping:
		ts := uint64(lr.Timestamp())
		b.mappings = append(b.mappings, mappingRow{
			bucket:      lp.Bucket(int64(ts / uint64(time.Second))),
			patternID:   lp.Uint(lr, lp.AttrPatternID),
			fingerprint: lp.Str(lr, lp.AttrFingerprint),
			ts:          ts,
			logID:       lp.Str(lr, lp.AttrLogID),
		})
	case lp.KindRecord:
		b.records = append(b.records, recordRow{
			ts:          uint64(lr.Timestamp()),
			line:        lr.Body().Str(),
			logID:       lp.Str(lr, lp.AttrLogID),
			fingerprint: lp.Str(lr, lp.AttrFingerprint),
			instance:    lp.Str(lr, lp.AttrInstance),
			kind:        lp.KindLine,
		})
	case lp.KindTemplate:
		b.templates = append(b.templates, templateRow{bucket: lp.Uint(lr, lp.AttrBucket), id: lp.Uint(lr, lp.AttrPatternID), template: lr.Body().Str()})
	case lp.KindEvolution:
		b.evolutions = append(b.evolutions, evolutionRow{from: lp.Uint(lr, lp.AttrFromID), to: lp.Uint(lr, lp.AttrToID), window: lp.Uint(lr, lp.AttrWindow)})
	case lp.KindSnapshot:
		b.snapshots = append(b.snapshots, snapshotRow{window: lp.Uint(lr, lp.AttrWindow), state: lr.Body().Str()})
	}
}

// add appends b, dropping rows over maxRows. Callers hold mu.
func (e *logsExporter) add(b buffers) {
	e.buf.records = capped(e.buf.records, b.records, &e.dropped)
	e.buf.mappings = capped(e.buf.mappings, b.mappings, &e.dropped)
	e.buf.templates = capped(e.buf.templates, b.templates, &e.dropped)
	e.buf.evolutions = append(e.buf.evolutions, b.evolutions...)
	e.buf.snapshots = append(e.buf.snapshots, b.snapshots...)
}

func capped[T any](dst, src []T, dropped *int) []T {
	n := min(len(src), max(0, maxRows-len(dst)))
	*dropped += len(src) - n
	return append(dst, src[:n]...)
}

func (e *logsExporter) loop(ctx context.Context) {
	defer close(e.done)
	ticker := time.NewTicker(flushInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			fctx, cancel := context.WithTimeout(ctx, flushTimeout)
			if err := e.flush(fctx); err != nil && ctx.Err() == nil {
				e.logger.Warn("logs pattern exporter: write failed, retrying", zap.Error(err))
			}
			cancel()
		}
	}
}

// flush writes every buffer; a buffer that fails is put back ahead of rows
// added meanwhile.
func (e *logsExporter) flush(ctx context.Context) error {
	e.mu.Lock()
	b, dropped := e.buf, e.dropped
	e.buf, e.dropped = buffers{}, 0
	e.mu.Unlock()
	if dropped > 0 {
		e.logger.Warn("logs pattern exporter: dropped rows, clickhouse is behind", zap.Int("rows", dropped))
	}
	var failed buffers
	rctx, cancel := context.WithTimeout(ctx, e.cfg.RecordTimeout)
	errR := e.store.insertRecords(rctx, b.records)
	cancel()
	if errR != nil {
		failed.records = b.records
	}
	errM := e.store.insertMappings(ctx, b.mappings)
	if errM != nil {
		failed.mappings = b.mappings
	}
	errT := e.store.insertTemplates(ctx, b.templates)
	if errT != nil {
		failed.templates = b.templates
	}
	errE := e.store.insertEvolutions(ctx, b.evolutions)
	if errE != nil {
		failed.evolutions = b.evolutions
	}
	errS := e.store.insertSnapshots(ctx, b.snapshots)
	if errS != nil {
		failed.snapshots = b.snapshots
	}
	e.mu.Lock()
	newer := e.buf
	e.buf = failed
	e.add(newer)
	e.mu.Unlock()
	return errors.Join(errR, errM, errT, errE, errS)
}

// Shutdown runs after the processor has stopped.
func (e *logsExporter) Shutdown(ctx context.Context) error {
	if e.cancel == nil {
		return nil
	}
	e.cancel()
	<-e.done
	err := e.flush(ctx)
	if err != nil {
		e.logger.Warn("logs pattern exporter: final write failed", zap.Error(err))
	}
	e.mu.Lock()
	departure := e.departure
	e.mu.Unlock()
	if departure != nil {
		if err := e.store.insertRecords(ctx, []recordRow{*departure}); err != nil {
			e.logger.Warn("logs pattern exporter: departure record failed", zap.Error(err))
		}
	}
	return e.store.close()
}
