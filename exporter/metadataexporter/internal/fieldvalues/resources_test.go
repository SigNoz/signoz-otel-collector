package fieldvalues

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/pdata/ptrace"
	"go.opentelemetry.io/collector/pipeline"

	"github.com/SigNoz/signoz-otel-collector/utils/fingerprint"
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

// A failed insert can take longer than the retry time. The time in which no
// values are inserted starts when the insert fails.
func TestRetryTimeStartsWhenTheInsertFails(t *testing.T) {
	e, w := newTestWriter(t, Settings{Signal: pipeline.SignalLogs})
	day := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	push := func(at time.Time) {
		e.now = func() time.Time { return at }
		e.WriteLogs(context.Background(), logsOf(t, map[string]any{"service.name": "checkout"}, nil))
	}
	failed := day.Add(2 * keysFlushInterval)

	w.failRows = 1
	w.beforeFailedRows = func() { e.now = func() time.Time { return failed } }
	push(day)
	push(failed.Add(keysFlushInterval - time.Millisecond))
	assert.Equal(t, 1, w.valueInserts, "no insert in the retry time after the failure")

	push(failed.Add(keysFlushInterval))
	rows, _ := w.takeRows()
	assert.Equal(t, []string{"service.name=checkout"}, rows)
}

// The id of a resource is the hash in the fingerprint that the logs and
// traces exporters store for it, so a row of this table and a row of a
// resource table of a signal have the same number for the same resource.
func TestResourceIDIsTheHashOfTheResourceFingerprint(t *testing.T) {
	e, w := newTestWriter(t, Settings{Signal: pipeline.SignalTraces})
	resource := map[string]any{
		"service.name":         "checkout",
		"k8s.pod.name":         "checkout-7f9c",
		"process.pid":          int64(4242),
		"deployment":           map[string]any{"tier": "canary"},
		"empty":                "",
		"process.command_line": strings.Repeat("x", maxValueBytes+1),
	}
	td := ptrace.NewTraces()
	rs := td.ResourceSpans().AppendEmpty()
	require.NoError(t, rs.Resource().Attributes().FromRaw(resource))
	rs.ScopeSpans().AppendEmpty().Spans().AppendEmpty()
	e.WriteTraces(context.Background(), td)

	rows, resources := w.takeRows()
	assert.Equal(t, []string{"deployment.tier=canary", "k8s.pod.name=checkout-7f9c", "process.pid=4242", "service.name=checkout"}, rows)
	want := fingerprint.FingerprintHash(rs.Resource().Attributes().AsRaw())
	assert.Equal(t, map[uint64]struct{}{want: {}}, resources, "the id has all attributes, also those with no row")
	assert.Contains(t, fingerprint.CalculateFingerprint(rs.Resource().Attributes().AsRaw(), fingerprint.ResourceHierarchy()), fmt.Sprintf(";hash=%d", want))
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

	e.WriteLogs(context.Background(), ld)
	assert.Equal(t, 0, w.valueInserts, "no row, so no insert")

	resources := e.newResourceRows()
	for i := 0; i < ld.ResourceLogs().Len(); i++ {
		resources.add(ld.ResourceLogs().At(i).Resource().Attributes(), false)
	}
	assert.Empty(t, resources.written, "the resources count as written, so the next push does not collect them again")
}
