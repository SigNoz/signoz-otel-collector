package signozlogspatternexporter

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/SigNoz/baseplate.go/drain3miner"
	"github.com/cenkalti/backoff/v4"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/pdata/plog"

	"github.com/SigNoz/signoz-otel-collector/exporter/signozlogspatternexporter/internal/metadata"
	"github.com/SigNoz/signoz-otel-collector/utils/fingerprint"
)

// windowSeconds versions evolution rows: a later row for the same old ID wins.
const windowSeconds = 10

// insertRetries is how often a failed template or evolution insert is retried
// before its rows are dropped.
const insertRetries = 3

type templateKey struct {
	bucket uint64
	id     uint64
}

// logsExporter mines each log's body_v2.message into this collector's
// Drain3 tree and writes a mapping per log, a template per new or wider
// pattern, and an evolution (old → new ID) when a pattern widens.
type logsExporter struct {
	cfg       *Config
	store     store
	miner     drain3miner.Miner
	telemetry *metadata.TelemetryBuilder

	lines   atomic.Int64
	created atomic.Int64
	widened atomic.Int64
	rows    rowCounts

	mu      sync.Mutex
	forward map[uint64]uint64
	reverse map[uint64][]uint64
	// changes and templates wait here for the next insert.
	changes    map[uint64]uint64
	templates  map[templateKey]string
	lastBucket uint64
}

func newExporter(cfg *Config, settings component.TelemetrySettings, st store) (*logsExporter, error) {
	m, err := drain3miner.New(cfg.minerConfig())
	if err != nil {
		return nil, err
	}
	e := &logsExporter{
		cfg:       cfg,
		store:     st,
		miner:     m,
		forward:   map[uint64]uint64{},
		reverse:   map[uint64][]uint64{},
		changes:   map[uint64]uint64{},
		templates: map[templateKey]string{},
	}
	if e.telemetry, err = newTelemetry(settings, e); err != nil {
		return nil, err
	}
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

func (e *logsExporter) shutdown(ctx context.Context) error {
	defer e.telemetry.Shutdown()
	if e.store == nil {
		return nil
	}
	e.writePending(ctx, time.Now())
	return e.store.close()
}

// push returns an error only when mappings fail, so the caller's retry mines
// the logs again. Templates and evolutions that still fail after
// insertRetries retries are dropped.
func (e *logsExporter) push(ctx context.Context, ld plog.Logs) error {
	now := time.Now()
	var mappings []mappingRow
	late := map[templateKey]string{}
	rls := ld.ResourceLogs()
	for i := 0; i < rls.Len(); i++ {
		fp := fingerprint.CalculateFingerprint(rls.At(i).Resource().Attributes().AsRaw(), fingerprint.ResourceHierarchy())
		sls := rls.At(i).ScopeLogs()
		for j := 0; j < sls.Len(); j++ {
			lrs := sls.At(j).LogRecords()
			for k := 0; k < lrs.Len(); k++ {
				if m, ok := e.mine(lrs.At(k), fp, now, late); ok {
					mappings = append(mappings, m)
				}
			}
		}
	}
	e.mu.Lock()
	for key, template := range late {
		e.templates[key] = template
	}
	if b := bucket(now.Unix()); b != e.lastBucket {
		for _, pat := range e.miner.Patterns() {
			e.templates[templateKey{b, pat.ID}] = pat.Template
		}
		e.lastBucket = b
	}
	e.mu.Unlock()

	start := time.Now()
	e.writePending(ctx, now)
	err := e.store.insertMappings(ctx, mappings)
	e.telemetry.SignozlogspatternexporterFlushDuration.Record(ctx, time.Since(start).Seconds())
	e.count(kindMapping, len(mappings), err)
	return err
}

// mine adds to late the (bucket, pattern) of a log from an earlier bucket,
// whose template the current bucket's rows don't cover.
func (e *logsExporter) mine(lr plog.LogRecord, fp string, now time.Time, late map[templateKey]string) (mappingRow, bool) {
	pat, ch := e.miner.Process(message(lr.Body()))
	e.lines.Add(1)
	if ch != nil {
		e.mu.Lock()
		e.templates[templateKey{bucket(now.Unix()), pat.ID}] = pat.Template
		if ch.From == 0 {
			e.created.Add(1)
		} else {
			e.widened.Add(1)
			e.link(ch.From, pat.ID)
		}
		e.mu.Unlock()
	}
	id := logID(lr)
	if id == "" {
		return mappingRow{}, false
	}
	ts := recordTime(lr, now)
	b := bucket(int64(ts / uint64(time.Second)))
	if b != bucket(now.Unix()) {
		late[templateKey{b, pat.ID}] = pat.Template
	}
	return mappingRow{bucket: b, patternID: pat.ID, fingerprint: fp, ts: ts, logID: id}, true
}

// writePending writes the waiting templates and evolutions.
func (e *logsExporter) writePending(ctx context.Context, now time.Time) {
	e.mu.Lock()
	templates, changes := e.templates, e.changes
	e.templates, e.changes = map[templateKey]string{}, map[uint64]uint64{}
	e.mu.Unlock()

	tRows := make([]templateRow, 0, len(templates))
	for k, t := range templates {
		tRows = append(tRows, templateRow{bucket: k.bucket, id: k.id, template: t})
	}
	window := uint64(now.Unix() / windowSeconds)
	eRows := make([]evolutionRow, 0, len(changes))
	for from, to := range changes {
		eRows = append(eRows, evolutionRow{from: from, to: to, window: window})
	}
	tErr := retry(ctx, func() error { return e.store.insertTemplates(ctx, tRows) })
	eErr := retry(ctx, func() error { return e.store.insertEvolutions(ctx, eRows) })
	e.count(kindTemplate, len(tRows), tErr)
	e.count(kindEvolution, len(eRows), eErr)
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

// link points from, and every ID already pointing at from, at to, so every
// chain stays one hop long. Links may be applied in any order. Callers hold mu.
func (e *logsExporter) link(from, to uint64) {
	if t, ok := e.forward[to]; ok {
		to = t
	}
	if from == to {
		return
	}
	if old, ok := e.forward[from]; ok {
		e.removeReverse(old, from)
	}
	e.forward[from] = to
	e.reverse[to] = append(e.reverse[to], from)
	e.changes[from] = to
	moved := e.reverse[from]
	delete(e.reverse, from)
	for _, k := range moved {
		e.forward[k] = to
		e.changes[k] = to
	}
	e.reverse[to] = append(e.reverse[to], moved...)
}

func (e *logsExporter) removeReverse(to, from uint64) {
	ids := e.reverse[to]
	for i, id := range ids {
		if id == from {
			ids[i] = ids[len(ids)-1]
			ids = ids[:len(ids)-1]
			break
		}
	}
	if len(ids) == 0 {
		delete(e.reverse, to)
		return
	}
	e.reverse[to] = ids
}
