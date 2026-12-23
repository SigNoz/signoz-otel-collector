package fieldvalues

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cespare/xxhash/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/ptrace"
	"go.opentelemetry.io/collector/pipeline"

	"github.com/SigNoz/signoz-otel-collector/utils/fingerprint"
)

// takeRows returns the rows written since the last call, as sorted lines of
// name and value, and the resource ids of the rows. The line of a field that
// is not in the id of its resource says so.
func (w *fakeWriter) takeRows() (lines []string, resources map[uint64]struct{}) {
	resources = make(map[uint64]struct{})
	for _, r := range w.rows {
		if r.key.ctx != contextResource {
			continue
		}
		line := r.key.name + "=" + r.str
		if !r.inHash {
			line += " (not in the id)"
		}
		lines = append(lines, line)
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

	p := e.newPush(context.Background())
	for i := 0; i < ld.ResourceLogs().Len(); i++ {
		p.addResource(ld.ResourceLogs().At(i).Resource().Attributes(), false)
	}
	assert.Empty(t, p.written, "the resources count as written, so the next push does not collect them again")
}

// An attribute with more values in a day than the limit leaves the id of a
// resource, so that each new value is one row and not a new resource. The
// id is then the fingerprint hash of the other attributes.
func TestResourceAttributeOverItsLimitLeavesTheID(t *testing.T) {
	e, w := newTestWriter(t, Settings{Signal: pipeline.SignalLogs})
	e.fields.limit = 3
	resource := func(pod string) map[string]any {
		return map[string]any{"service.name": "checkout", "k8s.namespace.name": "shop", "k8s.pod.name": pod}
	}
	push := func(pod string) {
		e.WriteLogs(context.Background(), logsOf(t, resource(pod), nil))
	}
	withoutPod := fingerprint.FingerprintHash(map[string]any{"service.name": "checkout", "k8s.namespace.name": "shop"})

	want := map[uint64]struct{}{}
	for _, pod := range []string{"pod-1", "pod-2", "pod-3"} {
		push(pod)
		want[fingerprint.FingerprintHash(resource(pod))] = struct{}{}
	}
	rows, resources := w.takeRows()
	assert.Len(t, rows, 9)
	assert.Equal(t, want, resources, "up to the limit, the id has each attribute")

	w.failRows = 1
	push("pod-4")
	e.valuesRetryAt.Store(0)
	push("pod-4")
	rows, resources = w.takeRows()
	assert.Equal(t, []string{"k8s.namespace.name=shop", "k8s.pod.name=pod-4 (not in the id)", "service.name=checkout"}, rows, "the value that passes the limit, after a failed insert")
	assert.Equal(t, map[uint64]struct{}{withoutPod: {}}, resources)

	push("pod-5")
	push("pod-5")
	push("pod-1")
	rows, resources = w.takeRows()
	assert.Equal(t, []string{"k8s.pod.name=pod-1 (not in the id)", "k8s.pod.name=pod-5 (not in the id)"}, rows, "a value is one row, written one time")
	assert.Equal(t, map[uint64]struct{}{withoutPod: {}}, resources)
}

// The count is of the attribute as the id has it: a value with no row and a
// map of a trace resource change the id too.
func TestValuesWithNoRowAndMapsCountForTheLimit(t *testing.T) {
	e, w := newTestWriter(t, Settings{Signal: pipeline.SignalTraces})
	e.fields.limit = 3
	withoutBoth := fingerprint.FingerprintHash(map[string]any{"service.name": "checkout"})
	for i := 1; i <= 5; i++ {
		td := ptrace.NewTraces()
		rs := td.ResourceSpans().AppendEmpty()
		require.NoError(t, rs.Resource().Attributes().FromRaw(map[string]any{
			"service.name":         "checkout",
			"process.command_line": strings.Repeat("x", maxValueBytes) + fmt.Sprint(i),
			"deployment":           map[string]any{"tier": fmt.Sprintf("canary-%d", i)},
		}))
		rs.ScopeSpans().AppendEmpty().Spans().AppendEmpty()
		e.WriteTraces(context.Background(), td)
		if i == 4 {
			w.takeRows()
		}
	}
	rows, resources := w.takeRows()
	assert.Equal(t, []string{"deployment.tier=canary-5 (not in the id)"}, rows)
	assert.Equal(t, map[uint64]struct{}{withoutBoth: {}}, resources)
}

func TestServiceNameHasNoLimit(t *testing.T) {
	e, w := newTestWriter(t, Settings{Signal: pipeline.SignalLogs})
	e.fields.limit = 3
	want := map[uint64]struct{}{}
	for i := 0; i < 10; i++ {
		resource := map[string]any{"service.name": fmt.Sprintf("service-%d", i)}
		e.WriteLogs(context.Background(), logsOf(t, resource, nil))
		want[fingerprint.FingerprintHash(resource)] = struct{}{}
	}
	rows, resources := w.takeRows()
	assert.Len(t, rows, 10)
	assert.Equal(t, want, resources)
}

// An attribute over its limit stays out of the id on the later days. If it
// came back, the rows that were written ahead for a day would have the ids
// of the day before, and each resource would be written at 00:00 UTC.
func TestAttributeOverItsLimitStaysOutOfTheID(t *testing.T) {
	e, w := newTestWriter(t, Settings{Signal: pipeline.SignalLogs})
	e.fields.limit = 3
	day := time.Date(2026, 11, 24, 0, 0, 0, 0, time.UTC)
	push := func(at time.Time, pod string) ([]string, map[uint64]struct{}) {
		e.now = func() time.Time { return at }
		e.WriteLogs(context.Background(), logsOf(t, map[string]any{"service.name": "checkout", "k8s.pod.name": pod}, nil))
		return w.takeRows()
	}
	withoutPod := map[uint64]struct{}{fingerprint.FingerprintHash(map[string]any{"service.name": "checkout"}): {}}
	want := []string{"k8s.pod.name=pod-9 (not in the id)", "service.name=checkout"}

	for i := 1; i <= 4; i++ {
		push(day.Add(12*time.Hour), fmt.Sprintf("pod-%d", i))
	}
	rows, resources := push(day.Add(36*time.Hour), "pod-9")
	assert.Equal(t, want, rows, "the day after, with no new value over the limit")
	assert.Equal(t, withoutPod, resources)

	rows, resources = push(day.Add(48*time.Hour-time.Millisecond), "pod-9")
	assert.Equal(t, want, rows, "written ahead for the third day")
	assert.Equal(t, withoutPod, resources)

	rows, _ = push(day.Add(48*time.Hour+time.Second), "pod-9")
	assert.Empty(t, rows, "the third day starts with the ids that were written ahead")
}

// The limit is for the new values of a day.
func TestCountOfValuesStartsAgainEachDay(t *testing.T) {
	e, w := newTestWriter(t, Settings{Signal: pipeline.SignalLogs})
	e.fields.limit = 3
	day := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	want := map[uint64]struct{}{}
	for i := 0; i < 6; i++ {
		resource := map[string]any{"service.name": "checkout", "k8s.pod.name": fmt.Sprintf("pod-%d", i)}
		e.now = func() time.Time { return day.Add(time.Duration(i/3) * 24 * time.Hour) }
		e.WriteLogs(context.Background(), logsOf(t, resource, nil))
		want[fingerprint.FingerprintHash(resource)] = struct{}{}
	}
	_, resources := w.takeRows()
	assert.Equal(t, want, resources, "three new values on each of two days")
}

func TestPushesAtTheSameTimeCountTheValues(t *testing.T) {
	e, w := newTestWriter(t, Settings{Signal: pipeline.SignalLogs})
	e.fields.limit = 3
	const pushers, pods = 8, 50
	var wg sync.WaitGroup
	for p := 0; p < pushers; p++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < pods; i++ {
				e.WriteLogs(context.Background(), logsOf(t, map[string]any{"service.name": "checkout", "k8s.pod.name": fmt.Sprintf("pod-%d-%d", p, i)}, nil))
			}
		}()
	}
	wg.Wait()
	values := map[string]struct{}{}
	for _, r := range w.rows {
		if r.key.name == "k8s.pod.name" {
			values[r.str] = struct{}{}
		}
	}
	assert.Len(t, values, pushers*pods, "each value has a row")
	assert.Contains(t, e.fields.overLimit(), "k8s.pod.name")
}

// The limit of the writer is 100,000, so the estimate must hold from a few
// values to more than the limit.
func TestValueCountEstimate(t *testing.T) {
	testCases := []struct {
		name      string
		registers int
		values    int
		tolerance float64
	}{
		{name: "Resource_OneValue", registers: resourceValueRegisters, values: 1, tolerance: 0.1},
		{name: "Resource_FewValues", registers: resourceValueRegisters, values: 4, tolerance: 0.1},
		{name: "Resource_BelowTheRegisters", registers: resourceValueRegisters, values: 100, tolerance: 0.1},
		{name: "Resource_AboveTheRegisters", registers: resourceValueRegisters, values: 5_000, tolerance: 0.1},
		{name: "Resource_AtTheLimit", registers: resourceValueRegisters, values: maxResourceFieldValues, tolerance: 0.1},
		{name: "Resource_TenTimesTheLimit", registers: resourceValueRegisters, values: 10 * maxResourceFieldValues, tolerance: 0.1},
		{name: "Record_FewValues", registers: recordValueRegisters, values: 3, tolerance: 0.2},
		{name: "Record_AtTheLimit", registers: recordValueRegisters, values: maxRecordFieldValues, tolerance: 0.2},
		{name: "Record_AtTheTopLevelLimit", registers: recordValueRegisters, values: maxTopLevelFieldValues, tolerance: 0.2},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			c := make(valueCount, testCase.registers)
			for i := 0; i < testCase.values; i++ {
				c.add(xxhash.Sum64String(fmt.Sprintf("value-%d", i)))
				c.add(xxhash.Sum64String(fmt.Sprintf("value-%d", i/2)))
			}
			assert.InEpsilon(t, float64(testCase.values), float64(c.estimate()), testCase.tolerance)
		})
	}
}

// A map from the wire can have a name two times. The id and the exporters
// of the signals keep the last value, so the first value must have no row:
// a filter on it would give the resource.
func TestResourceWithANameTwoTimesHasOneRowForIt(t *testing.T) {
	e, w := newTestWriter(t, Settings{Signal: pipeline.SignalLogs})
	e.fields.limit = 1
	push := func(pod string) ([]string, map[uint64]struct{}) {
		ld, err := (&plog.JSONUnmarshaler{}).UnmarshalLogs([]byte(`{"resourceLogs":[{"resource":{"attributes":[
			{"key":"service.name","value":{"stringValue":"cart"}},
			{"key":"k8s.pod.name","value":{"stringValue":"old-` + pod + `"}},
			{"key":"service.name","value":{"stringValue":"checkout"}},
			{"key":"k8s.pod.name","value":{"stringValue":"` + pod + `"}}]},"scopeLogs":[{"logRecords":[{}]}]}]}`))
		require.NoError(t, err)
		e.WriteLogs(context.Background(), ld)
		return w.takeRows()
	}

	rows, resources := push("checkout-7f9c")
	assert.Equal(t, []string{"k8s.pod.name=checkout-7f9c", "service.name=checkout"}, rows)
	assert.Equal(t, map[uint64]struct{}{fingerprint.FingerprintHash(map[string]any{"service.name": "checkout", "k8s.pod.name": "checkout-7f9c"}): {}}, resources)

	push("checkout-2b1d")
	rows, _ = push("checkout-9a3e")
	assert.Equal(t, []string{"k8s.pod.name=checkout-9a3e (not in the id)"}, rows, "also for an attribute that is not in the id")
}

// The attributes that are out of the id are held until a restart, so their
// count has a bound. An attribute that leaves the id gives its place in the
// counts to a new name.
func TestAttributesOutOfTheIDHaveABound(t *testing.T) {
	e, _ := newTestWriter(t, Settings{Signal: pipeline.SignalLogs})
	e.fields.limit = 1
	for _, push := range []struct{ names, value string }{{"first", "a"}, {"first", "b"}, {"second", "a"}, {"second", "b"}} {
		resource := map[string]any{}
		for i := 0; i < maxCountedResourceFields; i++ {
			resource[fmt.Sprintf("%s-%d", push.names, i)] = push.value
		}
		e.WriteLogs(context.Background(), logsOf(t, resource, nil))
	}
	over := e.fields.overLimit()
	assert.Len(t, over, maxCountedResourceFields)
	assert.Contains(t, over, "first-0")
	assert.NotContains(t, over, "second-0")
}
