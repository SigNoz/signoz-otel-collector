package signozlogspatternprocessor

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/SigNoz/baseplate.go/drain3miner"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.uber.org/zap"

	lp "github.com/SigNoz/signoz-otel-collector/pkg/logspattern"
)

const (
	windowSeconds = 10
	// keepWindows covers the time from a record's window to a departure
	// record that follows it.
	keepWindows = 30
	snapshotV1  = 1
)

type snapshotState struct {
	Version int               `json:"version"`
	Miner   json.RawMessage   `json:"miner"`
	Forward map[uint64]uint64 `json:"forward"`
}

type applied struct {
	instance    string
	logID       string
	fingerprint string
	ts          uint64
	patternID   uint64
}

// logsProcessor holds the pattern tree. Local items only read it; shared
// items, applied one at a time in queue order, are the only ones that change
// it, so every collector reading the same queue builds the same tree.
type logsProcessor struct {
	cfg      *Config
	logger   *zap.Logger
	next     consumer.Logs
	instance string

	miner atomic.Pointer[drain3miner.Miner]

	mu         sync.Mutex
	forward    map[uint64]uint64
	reverse    map[uint64][]uint64
	changes    map[uint64]uint64
	recent     map[uint64][]applied
	departed   []string
	lastBucket uint64
}

func newProcessor(cfg *Config, logger *zap.Logger, next consumer.Logs) (*logsProcessor, error) {
	instance := cfg.Instance
	if instance == "" {
		host, err := os.Hostname()
		if err != nil {
			return nil, fmt.Errorf("read hostname: %w", err)
		}
		instance = host
	}
	p := &logsProcessor{cfg: cfg, logger: logger, next: next, instance: instance}
	if err := p.reset(""); err != nil {
		return nil, err
	}
	return p, nil
}

func (p *logsProcessor) Capabilities() consumer.Capabilities {
	return consumer.Capabilities{MutatesData: false}
}

func (p *logsProcessor) Start(context.Context, component.Host) error { return nil }

func (p *logsProcessor) Shutdown(context.Context) error { return nil }

func (p *logsProcessor) ConsumeLogs(ctx context.Context, ld plog.Logs) error {
	out, rows := lp.NewBatch(lp.ScopeOut)
	rls := ld.ResourceLogs()
	for i := 0; i < rls.Len(); i++ {
		sls := rls.At(i).ScopeLogs()
		for j := 0; j < sls.Len(); j++ {
			switch sls.At(j).Scope().Name() {
			case lp.ScopeLocal:
				p.consumeLocal(sls.At(j).LogRecords(), rows)
			case lp.ScopeShared:
				p.mu.Lock()
				err := p.consumeShared(sls.At(j).LogRecords(), rows)
				p.mu.Unlock()
				if err != nil {
					return err
				}
			}
		}
	}
	p.mu.Lock()
	p.writeBucketTemplates(rows, time.Now())
	p.mu.Unlock()
	if rows.Len() == 0 {
		return nil
	}
	return p.next.ConsumeLogs(ctx, out)
}

func (p *logsProcessor) consumeLocal(lrs plog.LogRecordSlice, rows plog.LogRecordSlice) {
	m := *p.miner.Load()
	for k := 0; k < lrs.Len(); k++ {
		lr := lrs.At(k)
		line := lr.Body().Str()
		logID := lp.Str(lr, lp.AttrLogID)
		fp := lp.Str(lr, lp.AttrFingerprint)
		ts := uint64(lr.Timestamp())
		if pat, ok := m.Match(line); ok {
			appendMapping(rows, logID, fp, ts, pat.ID)
			continue
		}
		if !p.cfg.WidenLocal {
			appendRecord(rows, line, logID, fp, ts, p.instance)
			continue
		}
		pat, ch := m.Process(line)
		if ch != nil {
			p.mu.Lock()
			p.onChange(rows, pat, ch)
			p.writeChanges(rows, uint64(time.Now().Unix()/windowSeconds))
			p.mu.Unlock()
		}
		appendMapping(rows, logID, fp, ts, pat.ID)
	}
}

// consumeShared runs under mu.
func (p *logsProcessor) consumeShared(lrs plog.LogRecordSlice, rows plog.LogRecordSlice) error {
	for k := 0; k < lrs.Len(); k++ {
		lr := lrs.At(k)
		switch lp.Str(lr, lp.AttrKind) {
		case lp.KindStart:
			if err := p.reset(lr.Body().Str()); err != nil {
				return err
			}
		case lp.KindLine:
			pat, ch := (*p.miner.Load()).Process(lr.Body().Str())
			if ch != nil {
				p.onChange(rows, pat, ch)
			}
			a := applied{
				instance:    lp.Str(lr, lp.AttrInstance),
				logID:       lp.Str(lr, lp.AttrLogID),
				fingerprint: lp.Str(lr, lp.AttrFingerprint),
				ts:          uint64(lr.Timestamp()),
				patternID:   pat.ID,
			}
			w := lp.Uint(lr, lp.AttrWindow)
			p.recent[w] = append(p.recent[w], a)
			if a.instance == p.instance {
				appendMapping(rows, a.logID, a.fingerprint, a.ts, a.patternID)
			}
		case lp.KindDeparture:
			if inst := lp.Str(lr, lp.AttrInstance); inst != p.instance {
				p.departed = append(p.departed, inst)
			}
		case lp.KindWindowEnd:
			if err := p.endWindow(rows, lp.Uint(lr, lp.AttrWindow)); err != nil {
				return err
			}
		}
	}
	return nil
}

// endWindow writes the window's changes, maps the pending logs of
// collectors that left in it, and snapshots the tree. Departures wait for the
// window's end because a departure record sorts ahead of the leaver's last
// records in its window. Every collector writes the same rows; the mappings
// table collapses them.
func (p *logsProcessor) endWindow(rows plog.LogRecordSlice, w uint64) error {
	p.writeChanges(rows, w)
	for _, inst := range p.departed {
		for _, as := range p.recent {
			for _, a := range as {
				if a.instance == inst {
					appendMapping(rows, a.logID, a.fingerprint, a.ts, a.patternID)
				}
			}
		}
	}
	p.departed = p.departed[:0]
	for rw := range p.recent {
		if rw+keepWindows <= w {
			delete(p.recent, rw)
		}
	}
	if w%uint64(p.cfg.SnapshotEvery) != 0 {
		return nil
	}
	state, err := p.snapshot()
	if err != nil {
		return err
	}
	lr := rows.AppendEmpty()
	lr.Attributes().PutStr(lp.AttrKind, lp.KindSnapshot)
	lp.PutUint(lr, lp.AttrWindow, w)
	lr.Body().SetStr(string(state))
	return nil
}

// reset replaces the tree with a snapshot, or an empty tree when state is
// empty or not a snapshot this version wrote. Runs under mu, or before start.
func (p *logsProcessor) reset(state string) error {
	m, err := drain3miner.New(p.cfg.minerConfig())
	if err != nil {
		return err
	}
	forward := map[uint64]uint64{}
	if state != "" {
		var s snapshotState
		if err := json.Unmarshal([]byte(state), &s); err != nil || s.Version != snapshotV1 {
			p.logger.Warn("logs pattern processor: ignoring snapshot in an unknown format")
		} else if err := m.LoadState(s.Miner); err != nil {
			return fmt.Errorf("load snapshot: %w", err)
		} else if s.Forward != nil {
			forward = s.Forward
		}
	}
	p.miner.Store(&m)
	p.forward = forward
	p.reverse = map[uint64][]uint64{}
	for from, to := range forward {
		p.reverse[to] = append(p.reverse[to], from)
	}
	p.changes = map[uint64]uint64{}
	p.recent = map[uint64][]applied{}
	p.departed = nil
	p.lastBucket = 0
	return nil
}

func (p *logsProcessor) snapshot() ([]byte, error) {
	state, err := (*p.miner.Load()).State()
	if err != nil {
		return nil, err
	}
	return json.Marshal(snapshotState{Version: snapshotV1, Miner: state, Forward: p.forward})
}

func (p *logsProcessor) onChange(rows plog.LogRecordSlice, pat drain3miner.Pattern, ch *drain3miner.Change) {
	appendTemplate(rows, lp.Bucket(time.Now().Unix()), pat.ID, pat.Template)
	if ch.From == 0 {
		p.goLive(pat.ID)
		return
	}
	p.link(ch.From, pat.ID)
}

// goLive makes id its own pattern again when an earlier change pointed it
// elsewhere.
func (p *logsProcessor) goLive(id uint64) {
	old, ok := p.forward[id]
	if !ok {
		return
	}
	p.removeReverse(old, id)
	delete(p.forward, id)
	p.changes[id] = id
}

// link points from, and every ID already pointing at from, at to, so every
// chain stays one hop long.
func (p *logsProcessor) link(from, to uint64) {
	if t, ok := p.forward[to]; ok {
		to = t
	}
	if from == to {
		return
	}
	if old, ok := p.forward[from]; ok {
		p.removeReverse(old, from)
	}
	p.forward[from] = to
	p.reverse[to] = append(p.reverse[to], from)
	p.changes[from] = to
	moved := p.reverse[from]
	delete(p.reverse, from)
	for _, k := range moved {
		p.forward[k] = to
		p.changes[k] = to
	}
	p.reverse[to] = append(p.reverse[to], moved...)
}

func (p *logsProcessor) removeReverse(to, from uint64) {
	ids := p.reverse[to]
	for i, id := range ids {
		if id == from {
			ids[i] = ids[len(ids)-1]
			ids = ids[:len(ids)-1]
			break
		}
	}
	if len(ids) == 0 {
		delete(p.reverse, to)
		return
	}
	p.reverse[to] = ids
}

func (p *logsProcessor) writeChanges(rows plog.LogRecordSlice, w uint64) {
	for from, to := range p.changes {
		lr := rows.AppendEmpty()
		lr.Attributes().PutStr(lp.AttrKind, lp.KindEvolution)
		lp.PutUint(lr, lp.AttrFromID, from)
		lp.PutUint(lr, lp.AttrToID, to)
		lp.PutUint(lr, lp.AttrWindow, w)
	}
	clear(p.changes)
}

// writeBucketTemplates writes every pattern once per 30-minute bucket, so a
// bucket's templates are found without looking back.
func (p *logsProcessor) writeBucketTemplates(rows plog.LogRecordSlice, now time.Time) {
	b := lp.Bucket(now.Unix())
	if b == p.lastBucket {
		return
	}
	for _, pat := range (*p.miner.Load()).Patterns() {
		appendTemplate(rows, b, pat.ID, pat.Template)
	}
	p.lastBucket = b
}

func appendMapping(rows plog.LogRecordSlice, logID, fp string, ts, patternID uint64) {
	if logID == "" {
		return
	}
	lr := rows.AppendEmpty()
	lr.Attributes().PutStr(lp.AttrKind, lp.KindMapping)
	lr.Attributes().PutStr(lp.AttrLogID, logID)
	lr.Attributes().PutStr(lp.AttrFingerprint, fp)
	lp.PutUint(lr, lp.AttrPatternID, patternID)
	lr.SetTimestamp(pcommon.Timestamp(ts))
}

func appendRecord(rows plog.LogRecordSlice, line, logID, fp string, ts uint64, instance string) {
	lr := rows.AppendEmpty()
	lr.Attributes().PutStr(lp.AttrKind, lp.KindRecord)
	lr.Attributes().PutStr(lp.AttrLogID, logID)
	lr.Attributes().PutStr(lp.AttrFingerprint, fp)
	lr.Attributes().PutStr(lp.AttrInstance, instance)
	lr.SetTimestamp(pcommon.Timestamp(ts))
	lr.Body().SetStr(line)
}

func appendTemplate(rows plog.LogRecordSlice, bucket, id uint64, template string) {
	lr := rows.AppendEmpty()
	lr.Attributes().PutStr(lp.AttrKind, lp.KindTemplate)
	lp.PutUint(lr, lp.AttrBucket, bucket)
	lp.PutUint(lr, lp.AttrPatternID, id)
	lr.Body().SetStr(template)
}
