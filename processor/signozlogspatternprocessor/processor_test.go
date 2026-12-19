package signozlogspatternprocessor

import (
	"context"
	"sort"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/consumer/consumertest"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.uber.org/zap"

	lp "github.com/SigNoz/signoz-otel-collector/pkg/logspattern"
)

type queuedLine struct {
	line     string
	logID    string
	instance string
}

func newTestProcessor(t *testing.T, instance string, widen bool) (*logsProcessor, *consumertest.LogsSink) {
	t.Helper()
	cfg := createDefaultConfig()
	cfg.Instance = instance
	cfg.WidenLocal = widen
	cfg.SnapshotEvery = 2
	sink := &consumertest.LogsSink{}
	p, err := newProcessor(cfg, zap.NewNop(), sink)
	require.NoError(t, err)
	return p, sink
}

func localBatch(lines map[string]string) plog.Logs {
	ld, lrs := lp.NewBatch(lp.ScopeLocal)
	ids := make([]string, 0, len(lines))
	for id := range lines {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		lr := lrs.AppendEmpty()
		lr.Body().SetStr(lines[id])
		lr.Attributes().PutStr(lp.AttrLogID, id)
		lr.Attributes().PutStr(lp.AttrFingerprint, "fp")
		lr.SetTimestamp(pcommon.Timestamp(1_700_000_000_000_000_000))
	}
	return ld
}

func sharedBatch(window uint64, start bool, items []queuedLine, departures ...string) plog.Logs {
	ld, lrs := lp.NewBatch(lp.ScopeShared)
	if start {
		lrs.AppendEmpty().Attributes().PutStr(lp.AttrKind, lp.KindStart)
	}
	for _, inst := range departures {
		lr := lrs.AppendEmpty()
		lr.Attributes().PutStr(lp.AttrKind, lp.KindDeparture)
		lr.Attributes().PutStr(lp.AttrInstance, inst)
		lp.PutUint(lr, lp.AttrWindow, window)
	}
	for _, it := range items {
		lr := lrs.AppendEmpty()
		lr.Attributes().PutStr(lp.AttrKind, lp.KindLine)
		lr.Attributes().PutStr(lp.AttrInstance, it.instance)
		lr.Attributes().PutStr(lp.AttrLogID, it.logID)
		lr.Attributes().PutStr(lp.AttrFingerprint, "fp")
		lp.PutUint(lr, lp.AttrWindow, window)
		lr.Body().SetStr(it.line)
	}
	end := lrs.AppendEmpty()
	end.Attributes().PutStr(lp.AttrKind, lp.KindWindowEnd)
	lp.PutUint(end, lp.AttrWindow, window)
	return ld
}

func rowsOf(sink *consumertest.LogsSink, kind string) []plog.LogRecord {
	var out []plog.LogRecord
	for _, ld := range sink.AllLogs() {
		lrs := ld.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords()
		for i := 0; i < lrs.Len(); i++ {
			if lp.Str(lrs.At(i), lp.AttrKind) == kind {
				out = append(out, lrs.At(i))
			}
		}
	}
	return out
}

func mappings(sink *consumertest.LogsSink) map[string]uint64 {
	out := map[string]uint64{}
	for _, lr := range rowsOf(sink, lp.KindMapping) {
		out[lp.Str(lr, lp.AttrLogID)] = lp.Uint(lr, lp.AttrPatternID)
	}
	return out
}

func templates(t *testing.T, p *logsProcessor) []string {
	t.Helper()
	var out []string
	for _, pat := range (*p.miner.Load()).Patterns() {
		out = append(out, pat.Template)
	}
	sort.Strings(out)
	return out
}

func TestLocal(t *testing.T) {
	testCases := []struct {
		name         string
		widen        bool
		wantMappings int
		wantRecords  int
	}{
		{name: "Shared_UnknownLines_Queued", widen: false, wantMappings: 0, wantRecords: 2},
		{name: "WidenLocal_UnknownLines_Mapped", widen: true, wantMappings: 2, wantRecords: 0},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			p, sink := newTestProcessor(t, "a", testCase.widen)
			require.NoError(t, p.ConsumeLogs(context.Background(), localBatch(map[string]string{"1": "user 42 logged in", "2": "disk sda full"})))
			assert.Len(t, rowsOf(sink, lp.KindMapping), testCase.wantMappings)
			assert.Len(t, rowsOf(sink, lp.KindRecord), testCase.wantRecords)
		})
	}
}

// Collectors that read the same queue build the same tree, and each log is
// mapped once, by the collector that queued it.
func TestShared_SameQueue_SameTree(t *testing.T) {
	ctx := context.Background()
	a, sinkA := newTestProcessor(t, "a", false)
	b, sinkB := newTestProcessor(t, "b", false)

	require.NoError(t, a.ConsumeLogs(ctx, localBatch(map[string]string{"a1": "user 42 logged in"})))
	require.NoError(t, b.ConsumeLogs(ctx, localBatch(map[string]string{"b1": "user 7 logged in", "b2": "disk sda full"})))
	var queue []queuedLine
	for _, sink := range []*consumertest.LogsSink{sinkA, sinkB} {
		for _, lr := range rowsOf(sink, lp.KindRecord) {
			queue = append(queue, queuedLine{line: lr.Body().Str(), logID: lp.Str(lr, lp.AttrLogID), instance: lp.Str(lr, lp.AttrInstance)})
		}
	}
	require.Len(t, queue, 3)
	sort.Slice(queue, func(i, j int) bool { return queue[i].logID < queue[j].logID })

	for _, p := range []*logsProcessor{a, b} {
		require.NoError(t, p.ConsumeLogs(ctx, sharedBatch(1, true, queue)))
	}
	assert.Equal(t, templates(t, a), templates(t, b))
	assert.Equal(t, []string{"disk sda full", "user <*> logged in"}, templates(t, a))

	mA, mB := mappings(sinkA), mappings(sinkB)
	assert.Equal(t, []string{"a1"}, keys(mA))
	assert.Equal(t, []string{"b1", "b2"}, keys(mB))

	require.NoError(t, a.ConsumeLogs(ctx, localBatch(map[string]string{"a2": "user 9 logged in"})))
	assert.Equal(t, mB["b1"], mappings(sinkA)["a2"])
}

// Handoff items are mapped by every collector with the pattern each line
// fits once its window is applied.
func TestShared_Handoff_OthersMapIdentically(t *testing.T) {
	ctx := context.Background()
	b, sinkB := newTestProcessor(t, "b", false)
	c, sinkC := newTestProcessor(t, "c", false)
	queue := []queuedLine{
		{line: "user 42 logged in", logID: "a1", instance: "a"},
		{line: "user 7 logged in", logID: "a2", instance: "a"},
	}
	for _, p := range []*logsProcessor{b, c} {
		require.NoError(t, p.ConsumeLogs(ctx, sharedBatch(1, true, queue)))
		ld := sharedBatch(1, false, nil)
		lrs := ld.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords()
		lrs.RemoveIf(func(plog.LogRecord) bool { return true })
		for _, it := range queue {
			lr := lrs.AppendEmpty()
			lr.Attributes().PutStr(lp.AttrKind, lp.KindHandoff)
			lr.Attributes().PutStr(lp.AttrLogID, it.logID)
			lr.Body().SetStr(it.line)
		}
		require.NoError(t, p.ConsumeLogs(ctx, ld))
	}
	mB, mC := mappings(sinkB), mappings(sinkC)
	assert.Len(t, rowsOf(sinkB, lp.KindMapping), 2)
	assert.Equal(t, []string{"a1", "a2"}, keys(mB))
	assert.Equal(t, mB["a1"], mB["a2"])
	assert.Equal(t, mB, mC)
}

func TestShutdown_SendsFirstWindowNotApplied(t *testing.T) {
	ctx := context.Background()
	p, sink := newTestProcessor(t, "a", false)
	require.NoError(t, p.ConsumeLogs(ctx, sharedBatch(7, true, nil)))
	require.NoError(t, p.Shutdown(ctx))
	deps := rowsOf(sink, lp.KindDeparture)
	require.Len(t, deps, 1)
	assert.Equal(t, uint64(8), lp.Uint(deps[0], lp.AttrWindow))
	assert.Equal(t, "a", lp.Str(deps[0], lp.AttrInstance))
}

func TestShared_Widening_WritesEvolutionAndSnapshot(t *testing.T) {
	ctx := context.Background()
	p, sink := newTestProcessor(t, "a", false)
	require.NoError(t, p.ConsumeLogs(ctx, sharedBatch(1, true, []queuedLine{{line: "user 42 logged in", logID: "x1", instance: "b"}})))
	require.NoError(t, p.ConsumeLogs(ctx, sharedBatch(2, false, []queuedLine{{line: "user 7 logged in", logID: "x2", instance: "b"}})))

	evolutions := rowsOf(sink, lp.KindEvolution)
	require.Len(t, evolutions, 1)
	assert.Equal(t, uint64(2), lp.Uint(evolutions[0], lp.AttrWindow))
	assert.NotEqual(t, lp.Uint(evolutions[0], lp.AttrFromID), lp.Uint(evolutions[0], lp.AttrToID))

	snaps := rowsOf(sink, lp.KindSnapshot)
	require.Len(t, snaps, 1)
	restored, _ := newTestProcessor(t, "z", false)
	require.NoError(t, restored.ConsumeLogs(ctx, func() plog.Logs {
		ld, lrs := lp.NewBatch(lp.ScopeShared)
		lr := lrs.AppendEmpty()
		lr.Attributes().PutStr(lp.AttrKind, lp.KindStart)
		lr.Body().SetStr(snaps[0].Body().Str())
		return ld
	}()))
	assert.Equal(t, templates(t, p), templates(t, restored))
	assert.Equal(t, p.forward, restored.forward)
}

func keys(m map[string]uint64) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
