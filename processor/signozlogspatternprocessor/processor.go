package signozlogspatternprocessor

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/SigNoz/baseplate.go/drain3miner"
	"github.com/google/uuid"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
	semconv "go.opentelemetry.io/otel/semconv/v1.27.0"

	lp "github.com/SigNoz/signoz-otel-collector/pkg/logspattern"
	"github.com/SigNoz/signoz-otel-collector/processor/signozlogspatternprocessor/internal/metadata"
	"github.com/SigNoz/signoz-otel-collector/utils/fingerprint"
)

// logsProcessor mines each log's body_v2.message into this collector's
// Drain3 tree and reports, as rows, each log's pattern and each pattern
// that is new or widens.
type logsProcessor struct {
	next      consumer.Logs
	instance  string
	miner     drain3miner.Miner
	telemetry *metadata.TelemetryBuilder

	lines   atomic.Int64
	created atomic.Int64
	widened atomic.Int64
}

func newProcessor(cfg *Config, settings component.TelemetrySettings, next consumer.Logs) (*logsProcessor, error) {
	m, err := drain3miner.New(cfg.minerConfig())
	if err != nil {
		return nil, err
	}
	p := &logsProcessor{next: next, miner: m, instance: instanceID(settings.Resource)}
	if p.telemetry, err = newTelemetry(settings, p); err != nil {
		return nil, err
	}
	return p, nil
}

func (p *logsProcessor) Capabilities() consumer.Capabilities {
	return consumer.Capabilities{MutatesData: false}
}

func (p *logsProcessor) Start(context.Context, component.Host) error { return nil }

func (p *logsProcessor) Shutdown(context.Context) error {
	p.telemetry.Shutdown()
	return nil
}

func (p *logsProcessor) ConsumeLogs(ctx context.Context, ld plog.Logs) error {
	out, rows := lp.NewBatch(lp.ScopeOut)
	now := time.Now()
	rls := ld.ResourceLogs()
	for i := 0; i < rls.Len(); i++ {
		fp := fingerprint.CalculateFingerprint(rls.At(i).Resource().Attributes().AsRaw(), fingerprint.ResourceHierarchy())
		sls := rls.At(i).ScopeLogs()
		for j := 0; j < sls.Len(); j++ {
			lrs := sls.At(j).LogRecords()
			for k := 0; k < lrs.Len(); k++ {
				p.consume(lrs.At(k), fp, rows, now)
			}
		}
	}
	if rows.Len() == 0 {
		return nil
	}
	return p.next.ConsumeLogs(ctx, out)
}

func (p *logsProcessor) consume(lr plog.LogRecord, fp string, rows plog.LogRecordSlice, now time.Time) {
	pat, ch := p.miner.Process(lp.Message(lr.Body()))
	p.lines.Add(1)
	if ch != nil {
		if ch.From == 0 {
			p.created.Add(1)
		} else {
			p.widened.Add(1)
		}
		c := rows.AppendEmpty()
		c.Attributes().PutStr(lp.AttrKind, lp.KindChange)
		lp.PutUint(c, lp.AttrFromID, ch.From)
		lp.PutUint(c, lp.AttrPatternID, pat.ID)
		c.Attributes().PutStr(lp.AttrInstanceID, p.instance)
		c.SetTimestamp(pcommon.NewTimestampFromTime(time.Now()))
		c.Body().SetStr(pat.Template)
	}
	logID := lp.LogID(lr)
	if logID == "" {
		return
	}
	m := rows.AppendEmpty()
	m.Attributes().PutStr(lp.AttrKind, lp.KindMapping)
	m.Attributes().PutStr(lp.AttrLogID, logID)
	m.Attributes().PutStr(lp.AttrInstanceID, p.instance)
	m.Attributes().PutStr(lp.AttrFingerprint, fp)
	lp.PutUint(m, lp.AttrPatternID, pat.ID)
	m.SetTimestamp(pcommon.Timestamp(lp.RecordTime(lr, now)))
}

// instanceID is the collector's service.instance.id, or a random UUID when
// it has none.
func instanceID(res pcommon.Resource) string {
	if v, ok := res.Attributes().Get(string(semconv.ServiceInstanceIDKey)); ok && v.AsString() != "" {
		return v.AsString()
	}
	return uuid.NewString()
}
