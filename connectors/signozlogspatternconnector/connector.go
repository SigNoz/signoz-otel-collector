package signozlogspatternconnector

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.uber.org/zap"

	"github.com/SigNoz/signoz-otel-collector/pkg/logspattern"
	"github.com/SigNoz/signoz-otel-collector/utils/fingerprint"
)

type item struct {
	line        string
	logID       string
	fingerprint string
	ts          uint64
}

// logsConnector copies each log's message, ID, timestamp and resource
// fingerprint into its own queue and returns at once; one goroutine sends
// them on as local items. It never fails, so the logs pipeline never stalls
// or redelivers because of mining.
type logsConnector struct {
	cfg     *Config
	logger  *zap.Logger
	next    consumer.Logs
	queue   chan []item
	queued  atomic.Int64
	dropped atomic.Int64
	done    chan struct{}
	once    sync.Once
}

func newConnector(cfg *Config, logger *zap.Logger, next consumer.Logs) *logsConnector {
	return &logsConnector{
		cfg:    cfg,
		logger: logger,
		next:   next,
		queue:  make(chan []item, cfg.QueueSize),
		done:   make(chan struct{}),
	}
}

func (c *logsConnector) Capabilities() consumer.Capabilities {
	return consumer.Capabilities{MutatesData: false}
}

func (c *logsConnector) Start(_ context.Context, _ component.Host) error {
	go c.run()
	return nil
}

func (c *logsConnector) ConsumeLogs(_ context.Context, ld plog.Logs) error {
	items := extract(ld, time.Now())
	if len(items) == 0 {
		return nil
	}
	if c.queued.Add(int64(len(items))) > int64(c.cfg.QueueSize) {
		c.queued.Add(-int64(len(items)))
		c.dropped.Add(int64(len(items)))
		return nil
	}
	select {
	case c.queue <- items:
	default:
		c.queued.Add(-int64(len(items)))
		c.dropped.Add(int64(len(items)))
	}
	return nil
}

func (c *logsConnector) run() {
	defer close(c.done)
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case items, ok := <-c.queue:
			if !ok {
				return
			}
			c.queued.Add(-int64(len(items)))
			if err := c.next.ConsumeLogs(context.Background(), toBatch(items)); err != nil {
				c.logger.Warn("logs pattern connector: mining failed", zap.Error(err))
			}
		case <-ticker.C:
			if n := c.dropped.Swap(0); n > 0 {
				c.logger.Warn("logs pattern connector: queue full, logs stored without a pattern", zap.Int64("logs", n))
			}
		}
	}
}

// Shutdown runs after the logs pipeline's receivers have stopped, so it
// drains what is queued before returning.
func (c *logsConnector) Shutdown(ctx context.Context) error {
	c.once.Do(func() { close(c.queue) })
	select {
	case <-c.done:
	case <-ctx.Done():
	}
	return nil
}

func extract(ld plog.Logs, now time.Time) []item {
	items := make([]item, 0, ld.LogRecordCount())
	rls := ld.ResourceLogs()
	for i := 0; i < rls.Len(); i++ {
		fp := fingerprint.CalculateFingerprint(rls.At(i).Resource().Attributes().AsRaw(), fingerprint.ResourceHierarchy())
		sls := rls.At(i).ScopeLogs()
		for j := 0; j < sls.Len(); j++ {
			lrs := sls.At(j).LogRecords()
			for k := 0; k < lrs.Len(); k++ {
				lr := lrs.At(k)
				items = append(items, item{
					line:        logspattern.Message(lr.Body()),
					logID:       logspattern.LogID(lr),
					fingerprint: fp,
					ts:          logspattern.RecordTime(lr, now),
				})
			}
		}
	}
	return items
}

func toBatch(items []item) plog.Logs {
	ld, lrs := logspattern.NewBatch(logspattern.ScopeLocal)
	lrs.EnsureCapacity(len(items))
	for _, it := range items {
		lr := lrs.AppendEmpty()
		lr.Body().SetStr(it.line)
		lr.SetTimestamp(pcommon.Timestamp(it.ts))
		lr.Attributes().PutStr(logspattern.AttrLogID, it.logID)
		lr.Attributes().PutStr(logspattern.AttrFingerprint, it.fingerprint)
	}
	return ld
}
