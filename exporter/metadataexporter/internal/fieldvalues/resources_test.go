package fieldvalues

import (
	"context"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/ptrace"
	"go.opentelemetry.io/collector/pipeline"
)

// takeRows returns the rows written since the last call, as sorted lines of
// name and value, and the resource ids of the rows.
func (w *fakeWriter) takeRows() (lines []string, resources map[uint64]struct{}) {
	resources = make(map[uint64]struct{})
	for _, r := range w.rows {
		lines = append(lines, r.p.name+"="+r.p.value)
		resources[r.resourceHash] = struct{}{}
	}
	w.rows = nil
	sort.Strings(lines)
	return lines, resources
}

func TestResourceIsWrittenOneTimeInAWindow(t *testing.T) {
	e, w := newTestWriter(t, Settings{Signal: pipeline.SignalLogs})
	day := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	push := func(at time.Time) {
		e.now = func() time.Time { return at }
		e.WriteLogs(context.Background(), logsOf(t, map[string]any{"service.name": "checkout", "k8s.pod.name": "checkout-7f9c"}, map[string]any{"http.method": "GET"}))
	}
	want := []string{"k8s.pod.name=checkout-7f9c", "service.name=checkout"}

	w.failRows = 1
	push(day)
	push(day.Add(keysFlushInterval - time.Millisecond))
	rows, _ := w.takeRows()
	assert.Empty(t, rows, "the insert failed")
	assert.Equal(t, 1, w.valueInserts, "no insert in the time after a failed insert")

	push(day.Add(keysFlushInterval))
	rows, resources := w.takeRows()
	assert.Equal(t, want, rows, "a push after that time writes the resource; a record attribute has no row")
	assert.Len(t, resources, 1, "the rows of a resource have one resource id")

	push(day.Add(time.Hour))
	rows, _ = w.takeRows()
	assert.Empty(t, rows, "the resource has its rows of the window")

	push(day.Add(12*time.Hour + time.Second))
	rows, _ = w.takeRows()
	assert.Equal(t, want, rows, "a new day writes the resource again")
}

func TestResourceIDIsTheSetOfItsPairs(t *testing.T) {
	id := func(attrs map[string]any) uint64 {
		m := pcommon.NewMap()
		require.NoError(t, m.FromRaw(attrs))
		return resourceHash(appendResourcePairs(nil, m, false))
	}
	checkout := id(map[string]any{"service.name": "checkout", "k8s.pod.name": "checkout-7f9c"})

	// This id is in the rows of the table, and each collector of a tenant
	// must give the same id to a resource.
	assert.Equal(t, uint64(0x356bc6d2c5f3961b), checkout)
	assert.Equal(t, checkout, id(map[string]any{"k8s.pod.name": "checkout-7f9c", "service.name": "checkout"}), "the order of the attributes does not change the id")
	assert.NotEqual(t, checkout, id(map[string]any{"service.name": "checkout", "k8s.pod.name": "checkout-2b4d"}))
	assert.NotEqual(t, checkout, id(map[string]any{"service.name": "checkout-7f9c", "k8s.pod.name": "checkout"}), "a value belongs to its field")
	assert.Equal(t, checkout, id(map[string]any{"service.name": "checkout", "k8s.pod.name": "checkout-7f9c", "empty": "", "process.command_line": strings.Repeat("x", maxValueBytes+1)}),
		"an empty value and a value that is too long have no row, so they are not a part of the id")
}

func TestResourcesOfOnePushAreWrittenOneTime(t *testing.T) {
	e, w := newTestWriter(t, Settings{Signal: pipeline.SignalLogs})
	ld := logsOf(t, map[string]any{"service.name": "checkout"}, nil)
	logsOf(t, map[string]any{"service.name": "checkout"}, nil).ResourceLogs().MoveAndAppendTo(ld.ResourceLogs())
	logsOf(t, map[string]any{"service.name": "cart", "process.pid": int64(7)}, nil).ResourceLogs().MoveAndAppendTo(ld.ResourceLogs())
	e.WriteLogs(context.Background(), ld)
	rows, resources := w.takeRows()
	assert.Equal(t, []string{"process.pid=7", "service.name=cart", "service.name=checkout"}, rows, "a resource value is a string, whatever its type")
	assert.Len(t, resources, 2)
}

// The traces exporter stores a map attribute of a resource as one string
// attribute for each leaf. The logs exporter stores it as one JSON string.
func TestResourceMapHasTheStoredNamesAndValues(t *testing.T) {
	resource := map[string]any{
		"service.name": "checkout",
		"deployment":   map[string]any{"tier": "canary", "replicas": int64(1234567), "zones": []any{"a", "b"}},
	}

	e, w := newTestWriter(t, Settings{Signal: pipeline.SignalTraces})
	td := ptrace.NewTraces()
	rs := td.ResourceSpans().AppendEmpty()
	require.NoError(t, rs.Resource().Attributes().FromRaw(resource))
	rs.ScopeSpans().AppendEmpty().Spans().AppendEmpty()
	e.WriteTraces(context.Background(), td)
	rows, _ := w.takeRows()
	assert.Equal(t, []string{
		"deployment.replicas=1.234567e+06",
		"deployment.tier=canary",
		"deployment.zones.0=a",
		"deployment.zones.1=b",
		"service.name=checkout",
	}, rows)

	e, w = newTestWriter(t, Settings{Signal: pipeline.SignalLogs})
	e.WriteLogs(context.Background(), logsOf(t, resource, nil))
	rows, _ = w.takeRows()
	assert.Equal(t, []string{
		`deployment={"replicas":1234567,"tier":"canary","zones":["a","b"]}`,
		"service.name=checkout",
	}, rows)
}

func TestResourceIsWrittenAheadForTheNextDay(t *testing.T) {
	e, w := newTestWriter(t, Settings{Signal: pipeline.SignalLogs})
	day := time.Date(2026, 11, 24, 0, 0, 0, 0, time.UTC)
	push := func(at time.Time) {
		e.now = func() time.Time { return at }
		e.WriteLogs(context.Background(), logsOf(t, map[string]any{"service.name": "checkout"}, nil))
	}

	push(day.Add(12 * time.Hour))
	require.Len(t, w.rows, 1)
	assert.Equal(t, day.Add(12*time.Hour).UnixMilli(), w.rows[0].seen)
	w.takeRows()

	// Each resource is due at its own moment of the last hour. At the last
	// millisecond of the day, each one is due.
	end := day.Add(24*time.Hour - time.Millisecond)
	w.failRows = 1
	push(end)
	e.valuesRetryAt.Store(0)
	push(end)
	require.Len(t, w.rows, 1, "a resource is marked for the next day only when the insert passes")
	assert.Equal(t, day.Add(24*time.Hour).UnixMilli(), w.rows[0].seen, "the row has the start of the next day, so a read of the next day has it")
	w.takeRows()

	push(end)
	push(day.Add(24*time.Hour + time.Second))
	push(day.Add(36 * time.Hour))
	rows, _ := w.takeRows()
	assert.Empty(t, rows, "the resource has its rows of the next day")
}

func TestResourceWithNoValueHasNoRows(t *testing.T) {
	e, w := newTestWriter(t, Settings{Signal: pipeline.SignalLogs})
	ld := logsOf(t, map[string]any{}, nil)
	logsOf(t, map[string]any{"empty": "", "process.command_line": strings.Repeat("x", maxValueBytes+1)}, nil).ResourceLogs().MoveAndAppendTo(ld.ResourceLogs())

	resources := e.newResourceRows()
	for i := 0; i < ld.ResourceLogs().Len(); i++ {
		resources.add(ld.ResourceLogs().At(i).Resource().Attributes(), false)
	}
	assert.Empty(t, resources.rows)
	assert.Empty(t, resources.written, "a resource with no row is not looked up in the set, and is not marked in it")

	e.WriteLogs(context.Background(), ld)
	rows, _ := w.takeRows()
	assert.Empty(t, rows)
}
