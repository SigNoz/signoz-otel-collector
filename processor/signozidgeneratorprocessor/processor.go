package signozidgeneratorprocessor

import (
	"context"
	"fmt"
	"time"

	"github.com/segmentio/ksuid"
	"go.opentelemetry.io/collector/pdata/plog"

	"github.com/SigNoz/signoz-otel-collector/utils"
)

type logsProcessor struct {
	attribute   string
	useObserved bool
}

func newLogsProcessor(cfg LogsConfig) *logsProcessor {
	return &logsProcessor{attribute: cfg.Attribute, useObserved: cfg.Timestamp == observedTimestampField}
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
	id, err := ksuid.NewRandomWithTime(p.recordTime(lr, now))
	if err != nil {
		return fmt.Errorf("generate log id: %w", err)
	}

	lr.Attributes().PutStr(p.attribute, id.String())

	return nil
}

func (p *logsProcessor) recordTime(lr plog.LogRecord, now time.Time) time.Time {
	if ots := lr.ObservedTimestamp(); p.useObserved && ots != 0 {
		return ots.AsTime()
	}

	return utils.LogTimestamp(lr, now).AsTime()
}
