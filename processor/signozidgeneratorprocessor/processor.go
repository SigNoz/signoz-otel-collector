package signozidgeneratorprocessor

import (
	"context"
	"fmt"
	"time"

	"github.com/segmentio/ksuid"
	"go.opentelemetry.io/collector/pdata/plog"

	"github.com/SigNoz/signoz-otel-collector/constants"
	"github.com/SigNoz/signoz-otel-collector/utils"
)

// processLogs writes a ksuid to each log's constants.LogIDAttributeKey. Its time
// part is the log's timestamp, else its observed timestamp, else the current time.
func processLogs(_ context.Context, ld plog.Logs) (plog.Logs, error) {
	now := time.Now()

	rls := ld.ResourceLogs()
	for i := 0; i < rls.Len(); i++ {
		sls := rls.At(i).ScopeLogs()
		for j := 0; j < sls.Len(); j++ {
			lrs := sls.At(j).LogRecords()
			for k := 0; k < lrs.Len(); k++ {
				if err := setID(lrs.At(k), now); err != nil {
					return ld, err
				}
			}
		}
	}

	return ld, nil
}

func setID(lr plog.LogRecord, now time.Time) error {
	ts, _ := utils.LogTimestamp(lr, now)
	id, err := ksuid.NewRandomWithTime(ts.AsTime())
	if err != nil {
		return fmt.Errorf("generate log id: %w", err)
	}

	lr.Attributes().PutStr(constants.LogIDAttributeKey, id.String())

	return nil
}
