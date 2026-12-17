package signozlogspatternreceiver

import (
	"context"
	"time"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.uber.org/zap"

	lp "github.com/SigNoz/signoz-otel-collector/pkg/logspattern"
)

const (
	stepTimeout = time.Minute
	// maxReplay caps the windows sent per step while catching up.
	maxReplay = 360
)

// logsReceiver reads the pending queue in closed windows and sends it on as
// shared items: first the latest snapshot as a start item, then each window's
// records in queue order followed by a window end, empty windows included. A
// departure in a window is replaced by the leaver's records from the window
// on its ts up to this one, sent as handoff items after the window's records. It
// keeps its cursor in memory and starts again from the snapshot on restart.
type logsReceiver struct {
	cfg       *Config
	logger    *zap.Logger
	next      consumer.Logs
	store     store
	windowSec int64
	graceSec  int64

	started bool
	cursor  uint64

	cancel context.CancelFunc
	done   chan struct{}
}

func newReceiver(cfg *Config, logger *zap.Logger, next consumer.Logs, st store) *logsReceiver {
	return &logsReceiver{
		cfg:       cfg,
		logger:    logger,
		next:      next,
		store:     st,
		windowSec: int64(tableWindow / time.Second),
		graceSec:  int64(cfg.Grace / time.Second),
	}
}

func (r *logsReceiver) Start(_ context.Context, _ component.Host) error {
	if r.store == nil {
		st, err := newClickhouseStore(r.cfg.DSN, r.cfg.Database)
		if err != nil {
			return err
		}
		r.store = st
	}
	ctx, cancel := context.WithCancel(context.Background())
	r.cancel = cancel
	r.done = make(chan struct{})
	go r.loop(ctx)
	return nil
}

func (r *logsReceiver) Shutdown(context.Context) error {
	if r.cancel == nil {
		return nil
	}
	r.cancel()
	<-r.done
	return r.store.close()
}

func (r *logsReceiver) loop(ctx context.Context) {
	defer close(r.done)
	ticker := time.NewTicker(tableWindow)
	defer ticker.Stop()
	for {
		stepCtx, cancel := context.WithTimeout(ctx, stepTimeout)
		if err := r.step(stepCtx); err != nil && ctx.Err() == nil {
			r.logger.Warn("logs pattern receiver: reading the pending queue failed", zap.Error(err))
		}
		cancel()
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (r *logsReceiver) step(ctx context.Context) error {
	now, err := r.store.now(ctx)
	if err != nil {
		return err
	}
	closable, ok := r.closable(now)
	if !ok {
		return nil
	}
	if !r.started {
		if err := r.begin(ctx, closable); err != nil {
			return err
		}
	}
	if closable <= r.cursor {
		return nil
	}
	to := min(closable, r.cursor+maxReplay)
	recs, err := r.store.records(ctx, r.cursor+1, to)
	if err != nil {
		return err
	}
	i := 0
	for w := r.cursor + 1; w <= to; w++ {
		ld, items := lp.NewBatch(lp.ScopeShared)
		var departures []queued
		for ; i < len(recs) && recs[i].window == w; i++ {
			if recs[i].kind == lp.KindDeparture {
				departures = append(departures, recs[i])
				continue
			}
			appendQueued(items, recs[i], recs[i].kind)
		}
		for _, d := range departures {
			from := uint64(d.ts.Unix() / r.windowSec)
			lines, err := r.store.instanceLines(ctx, d.instance, from, w)
			if err != nil {
				return err
			}
			for _, q := range lines {
				appendQueued(items, q, lp.KindHandoff)
			}
		}
		end := items.AppendEmpty()
		end.Attributes().PutStr(lp.AttrKind, lp.KindWindowEnd)
		lp.PutUint(end, lp.AttrWindow, w)
		if err := r.next.ConsumeLogs(ctx, ld); err != nil {
			return err
		}
		r.cursor = w
	}
	return nil
}

// begin sends the latest snapshot and starts the cursor after it. With no
// snapshot it starts from an empty tree and the oldest record kept.
func (r *logsReceiver) begin(ctx context.Context, closable uint64) error {
	w, state, found, err := r.store.latestSnapshot(ctx, closable)
	if err != nil {
		return err
	}
	cursor := w
	if !found {
		first, hasRecords, err := r.store.firstWindow(ctx)
		if err != nil {
			return err
		}
		cursor = closable
		if hasRecords && first > 0 && first-1 < closable {
			cursor = first - 1
		}
	}
	ld, items := lp.NewBatch(lp.ScopeShared)
	start := items.AppendEmpty()
	start.Attributes().PutStr(lp.AttrKind, lp.KindStart)
	start.Body().SetStr(state)
	if err := r.next.ConsumeLogs(ctx, ld); err != nil {
		return err
	}
	r.cursor = cursor
	r.started = true
	r.logger.Info("logs pattern receiver: started", zap.Bool("snapshot", found), zap.Uint64("cursor", cursor))
	return nil
}

// closable returns the last window whose end plus grace has passed.
func (r *logsReceiver) closable(now time.Time) (uint64, bool) {
	t := now.Unix() - r.graceSec
	if t < r.windowSec {
		return 0, false
	}
	return uint64(t/r.windowSec) - 1, true
}

func appendQueued(items plog.LogRecordSlice, q queued, kind string) {
	lr := items.AppendEmpty()
	lr.Attributes().PutStr(lp.AttrKind, kind)
	lr.Attributes().PutStr(lp.AttrInstance, q.instance)
	lp.PutUint(lr, lp.AttrWindow, q.window)
	lr.Body().SetStr(q.line)
	lr.Attributes().PutStr(lp.AttrLogID, q.logID)
	lr.Attributes().PutStr(lp.AttrFingerprint, q.fingerprint)
	lr.SetTimestamp(pcommon.NewTimestampFromTime(q.ts))
}
