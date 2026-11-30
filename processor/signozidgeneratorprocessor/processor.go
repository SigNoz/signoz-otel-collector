package signozidgeneratorprocessor

import (
	"context"
	"fmt"
	"time"

	"github.com/segmentio/ksuid"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
)

type logsProcessor struct {
	attribute   string
	useObserved bool
}

func newLogsProcessor(cfg LogsConfig) *logsProcessor {
	return &logsProcessor{attribute: cfg.Attribute, useObserved: cfg.Timestamp == TimestampObservedTimestamp}
}

func (p *logsProcessor) processLogs(_ context.Context, ld plog.Logs) (plog.Logs, error) {
	now := time.Now()
	rls := ld.ResourceLogs()
	for i := 0; i < rls.Len(); i++ {
		sls := rls.At(i).ScopeLogs()
		for j := 0; j < sls.Len(); j++ {
			lrs := sls.At(j).LogRecords()
			for k := 0; k < lrs.Len(); k++ {
				if err := p.setID(lrs.At(k), now); err != nil {
					return ld, err
				}
			}
		}
	}
	return ld, nil
}

func (p *logsProcessor) setID(lr plog.LogRecord, now time.Time) error {
	attrs := lr.Attributes()
	if v, ok := attrs.Get(p.attribute); ok && v.Str() != "" {
		return nil
	}
	id, err := ksuid.NewRandomWithTime(p.recordTime(lr, now))
	if err != nil {
		return fmt.Errorf("generate log id: %w", err)
	}
	attrs.PutStr(p.attribute, id.String())
	return nil
}

func (p *logsProcessor) recordTime(lr plog.LogRecord, now time.Time) time.Time {
	primary, secondary := lr.Timestamp(), lr.ObservedTimestamp()
	if p.useObserved {
		primary, secondary = secondary, primary
	}
	for _, ts := range []pcommon.Timestamp{primary, secondary} {
		if ts != 0 {
			return ts.AsTime()
		}
	}
	return now
}
