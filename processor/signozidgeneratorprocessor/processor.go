package signozidgeneratorprocessor

import (
	"context"
	"fmt"
	"time"

	"github.com/segmentio/ksuid"
	"go.opentelemetry.io/collector/pdata/plog"
)

type logsProcessor struct {
	attribute   string
	useObserved bool
}

func newLogsProcessor(cfg LogsConfig) *logsProcessor {
	return &logsProcessor{attribute: cfg.Attribute, useObserved: cfg.Timestamp == observedTimestampField}
}

func (p *logsProcessor) processLogs(_ context.Context, ld plog.Logs) (plog.Logs, error) {
	rls := ld.ResourceLogs()
	for i := 0; i < rls.Len(); i++ {
		sls := rls.At(i).ScopeLogs()
		for j := 0; j < sls.Len(); j++ {
			lrs := sls.At(j).LogRecords()
			for k := 0; k < lrs.Len(); k++ {
				if err := p.setID(lrs.At(k)); err != nil {
					return ld, err
				}
			}
		}
	}

	return ld, nil
}

func (p *logsProcessor) setID(lr plog.LogRecord) error {
	id, err := ksuid.NewRandomWithTime(p.recordTime(lr))
	if err != nil {
		return fmt.Errorf("generate log id: %w", err)
	}

	lr.Attributes().PutStr(p.attribute, id.String())

	return nil
}

func (p *logsProcessor) recordTime(lr plog.LogRecord) time.Time {
	primary, secondary := lr.Timestamp(), lr.ObservedTimestamp()
	if p.useObserved {
		primary, secondary = secondary, primary
	}

	if primary != 0 {
		return primary.AsTime()
	}

	return secondary.AsTime()
}
