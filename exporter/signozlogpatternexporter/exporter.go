package signozlogpatternexporter

import (
	"context"
	"encoding/binary"
	"sync"
	"time"

	"github.com/cenkalti/backoff/v4"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/otel/attribute"

	"github.com/SigNoz/signoz-otel-collector/exporter/signozlogpatternexporter/internal/metadata"
	lp "github.com/SigNoz/signoz-otel-collector/pkg/logpattern"
	"github.com/SigNoz/signoz-otel-collector/pkg/timebucketedset"
)

// insertRetries is how often a failed template or evolution insert is retried
// before its rows are dropped.
const insertRetries = 3

const bucketSeconds = 1800

// logsExporter writes the rows signozlogpatternconnector emits to ClickHouse.
type logsExporter struct {
	cfg       *Config
	store     store
	telemetry *metadata.TelemetryBuilder
	rows      rowCounts
	written   *timebucketedset.Set
}

func newExporter(id component.ID, cfg *Config, settings component.TelemetrySettings, st store) (*logsExporter, error) {
	written, err := timebucketedset.New(bucketSeconds*time.Second, timebucketedset.Config{MaxBucketSize: 32 << 20}, settings, attribute.String("exporter", id.String()))
	if err != nil {
		return nil, err
	}

	e := &logsExporter{cfg: cfg, store: st, written: written}

	telemetry, err := newTelemetry(settings, e)
	if err != nil {
		written.Shutdown()

		return nil, err
	}

	e.telemetry = telemetry

	return e, nil
}

func (e *logsExporter) start(context.Context, component.Host) error {
	if e.store != nil {
		return nil
	}

	st, err := newClickhouseStore(e.cfg.DSN)
	if err != nil {
		return err
	}

	e.store = st

	return nil
}

func (e *logsExporter) shutdown(context.Context) error {
	e.telemetry.Shutdown()
	e.written.Shutdown()

	if e.store == nil {
		return nil
	}

	return e.store.close()
}

type batchRows struct {
	mappings   []mappingRow
	templates  []templateRow
	evolutions []evolutionRow
}

// push writes a template row, from the mappings' text, for each pattern and
// bucket in the batch that has none written yet, and returns an error only when mappings fail, so the caller retries
// the batch. The three inserts run together; templates and evolutions that
// still fail after insertRetries retries are dropped.
func (e *logsExporter) push(ctx context.Context, ld plog.Logs) error {
	b := e.collect(ld)
	start := time.Now()

	var mErr, tErr, eErr error
	var wg sync.WaitGroup
	wg.Go(func() { mErr = e.store.insertMappings(ctx, b.mappings) })
	wg.Go(func() { tErr = retry(ctx, func() error { return e.store.insertTemplates(ctx, b.templates) }) })
	wg.Go(func() { eErr = retry(ctx, func() error { return e.store.insertEvolutions(ctx, b.evolutions) }) })
	wg.Wait()

	if tErr == nil {
		e.markWritten(b.templates)
	}

	e.telemetry.SignozlogpatternexporterFlushDuration.Record(ctx, time.Since(start).Seconds())
	e.count(kindMapping, len(b.mappings), mErr)
	e.count(kindTemplate, len(b.templates), tErr)
	e.count(kindEvolution, len(b.evolutions), eErr)

	return mErr
}

func retry(ctx context.Context, insert func() error) error {
	b := backoff.WithContext(backoff.WithMaxRetries(backoff.NewExponentialBackOff(), insertRetries), ctx)

	return backoff.Retry(insert, b)
}

func (e *logsExporter) count(kind, n int, err error) {
	result := resultWritten
	if err != nil {
		result = resultFailed
	}

	e.rows[kind][result].Add(int64(n))
}

func (e *logsExporter) collect(ld plog.Logs) batchRows {
	var b batchRows
	seen := map[templateKey]bool{}
	now := time.Now().UnixMilli()

	rls := ld.ResourceLogs()
	for i := 0; i < rls.Len(); i++ {
		sls := rls.At(i).ScopeLogs()
		for j := 0; j < sls.Len(); j++ {
			if sls.At(j).Scope().Name() != lp.ScopeOut {
				continue
			}

			lrs := sls.At(j).LogRecords()
			for k := 0; k < lrs.Len(); k++ {
				e.addRow(&b, seen, now, lrs.At(k))
			}
		}
	}

	return b
}

type templateKey struct{ bucket, id uint64 }

func (e *logsExporter) addRow(b *batchRows, seen map[templateKey]bool, now int64, lr plog.LogRecord) {
	switch lp.Str(lr, lp.AttrKind) {
	case lp.KindMapping:
		ts := uint64(lr.Timestamp())
		m := mappingRow{
			bucket:      bucket(ts),
			patternID:   lp.Uint(lr, lp.AttrPatternID),
			fingerprint: lp.Str(lr, lp.AttrFingerprint),
			ts:          ts,
			logID:       lp.Str(lr, lp.AttrLogID),
		}
		b.mappings = append(b.mappings, m)

		if k := (templateKey{m.bucket, m.patternID}); !seen[k] {
			seen[k] = true

			if write, _ := e.written.Plan(idKey(m.patternID), bucketMillis(m.bucket), now); write {
				b.templates = append(b.templates, templateRow{bucket: m.bucket, id: m.patternID, template: lr.Body().Str()})
			}
		}
	case lp.KindChange:
		if from := lp.Uint(lr, lp.AttrFromID); from != 0 {
			b.evolutions = append(b.evolutions, evolutionRow{from: from, to: lp.Uint(lr, lp.AttrPatternID), ts: uint64(lr.Timestamp())})
		}
	}
}

func (e *logsExporter) markWritten(rows []templateRow) {
	e.written.Apply(func(yield func([]byte, int64) bool) {
		for _, r := range rows {
			if !yield(idKey(r.id), bucketMillis(r.bucket)) {
				return
			}
		}
	})
}

func idKey(id uint64) []byte {
	return binary.LittleEndian.AppendUint64(nil, id)
}

func bucketMillis(bucketStart uint64) int64 {
	return int64(bucketStart) * 1000
}

func bucket(ns uint64) uint64 {
	s := ns / uint64(time.Second)

	return s - s%bucketSeconds
}
