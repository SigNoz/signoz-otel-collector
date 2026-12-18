package signozlogspatternexporter

import (
	"context"
	"time"

	"github.com/cenkalti/backoff/v4"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/pdata/plog"

	"github.com/SigNoz/signoz-otel-collector/exporter/signozlogspatternexporter/internal/metadata"
	lp "github.com/SigNoz/signoz-otel-collector/pkg/logspattern"
)

// insertRetries is how often a failed template or evolution insert is retried
// before its rows are dropped.
const insertRetries = 3

// logsExporter writes the rows signozlogspatternprocessor emits to ClickHouse.
type logsExporter struct {
	cfg       *Config
	store     store
	telemetry *metadata.TelemetryBuilder
	rows      rowCounts
}

func newExporter(cfg *Config, settings component.TelemetrySettings, st store) (*logsExporter, error) {
	e := &logsExporter{cfg: cfg, store: st}
	telemetry, err := newTelemetry(settings, e)
	if err != nil {
		return nil, err
	}
	e.telemetry = telemetry
	return e, nil
}

func (e *logsExporter) start(context.Context, component.Host) error {
	if e.store != nil {
		return nil
	}
	st, err := newClickhouseStore(e.cfg.DSN, e.cfg.Database)
	if err != nil {
		return err
	}
	e.store = st
	return nil
}

func (e *logsExporter) shutdown(context.Context) error {
	e.telemetry.Shutdown()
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

// push returns an error only when mappings fail, so the caller retries the
// batch. Templates and evolutions that still fail after insertRetries
// retries are dropped.
func (e *logsExporter) push(ctx context.Context, ld plog.Logs) error {
	b := collect(ld)
	start := time.Now()
	mErr := e.store.insertMappings(ctx, b.mappings)
	tErr := retry(ctx, func() error { return e.store.insertTemplates(ctx, b.templates) })
	eErr := retry(ctx, func() error { return e.store.insertEvolutions(ctx, b.evolutions) })
	e.telemetry.SignozlogspatternexporterFlushDuration.Record(ctx, time.Since(start).Seconds())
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

func collect(ld plog.Logs) batchRows {
	var b batchRows
	rls := ld.ResourceLogs()
	for i := 0; i < rls.Len(); i++ {
		sls := rls.At(i).ScopeLogs()
		for j := 0; j < sls.Len(); j++ {
			if sls.At(j).Scope().Name() != lp.ScopeOut {
				continue
			}
			lrs := sls.At(j).LogRecords()
			for k := 0; k < lrs.Len(); k++ {
				addRow(&b, lrs.At(k))
			}
		}
	}
	return b
}

func addRow(b *batchRows, lr plog.LogRecord) {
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
	case lp.KindTemplate:
		b.templates = append(b.templates, templateRow{bucket: lp.Uint(lr, lp.AttrBucket), id: lp.Uint(lr, lp.AttrPatternID), template: lr.Body().Str()})
	case lp.KindEvolution:
		b.evolutions = append(b.evolutions, evolutionRow{from: lp.Uint(lr, lp.AttrFromID), to: lp.Uint(lr, lp.AttrToID), window: lp.Uint(lr, lp.AttrWindow)})
	}
}
