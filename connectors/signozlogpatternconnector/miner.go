package signozlogpatternconnector

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/SigNoz/baseplate.go/drain3miner"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"

	"github.com/SigNoz/signoz-otel-collector/connectors/signozlogpatternconnector/internal/metadata"
	lp "github.com/SigNoz/signoz-otel-collector/pkg/logpattern"
	"github.com/SigNoz/signoz-otel-collector/utils"
	"github.com/SigNoz/signoz-otel-collector/utils/fingerprint"
)

// logsMiner mines each log's body_v2.message into this collector's
// Drain3 tree and reports, as rows, each log's pattern and each pattern
// that is new or widens.
type logsMiner struct {
	next      consumer.Logs
	miner     drain3miner.Miner
	telemetry *metadata.TelemetryBuilder

	lines   atomic.Int64
	created atomic.Int64
	widened atomic.Int64
}

func newMiner(cfg *Config, settings component.TelemetrySettings, next consumer.Logs) (*logsMiner, error) {
	m, err := drain3miner.New(cfg.minerConfig())
	if err != nil {
		return nil, err
	}

	p := &logsMiner{next: next, miner: m}
	if p.telemetry, err = newTelemetry(settings, p); err != nil {
		return nil, err
	}

	return p, nil
}

func (p *logsMiner) Capabilities() consumer.Capabilities {
	return consumer.Capabilities{MutatesData: false}
}

func (p *logsMiner) Shutdown(context.Context) error {
	p.telemetry.Shutdown()
	return nil
}

func (p *logsMiner) ConsumeLogs(ctx context.Context, ld plog.Logs) error {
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

func (p *logsMiner) consume(lr plog.LogRecord, fp string, rows plog.LogRecordSlice, now time.Time) {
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
	m.Attributes().PutStr(lp.AttrFingerprint, fp)
	lp.PutUint(m, lp.AttrPatternID, pat.ID)
	ts, _ := utils.LogTimestamp(lr, now)
	m.SetTimestamp(ts)
	m.Body().SetStr(pat.Template)
}
