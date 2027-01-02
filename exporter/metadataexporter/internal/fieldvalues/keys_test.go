package fieldvalues

import (
	"context"
	"errors"
	"math"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/ptrace"
	"go.opentelemetry.io/collector/pipeline"
	"go.uber.org/zap"
)

type fakeWriter struct {
	// mu is for the pushes of a test that run at the same time.
	mu           sync.Mutex
	keys         []fieldKey
	failKeys     int
	rows         []row
	failRows     int
	valueInserts int
	// beforeFailedRows runs in an insert of values that fails.
	beforeFailedRows func()
	// duringRows runs one time, at the start of the next insert of values.
	duringRows func()
	// beforeRows runs at the start of each insert of values.
	beforeRows func()
	// waiting is closed by the next insert, which then waits for the end of
	// its context.
	waiting chan struct{}

	overLimit     []overField
	failOverLimit int
	// inDatabase is the result of the read of the fields over their limit,
	// with inDatabaseDay as the last day of the rows of each field. since
	// is the first day of the last read.
	inDatabase    []fieldKey
	inDatabaseDay uint64
	failRead      bool
	since         uint64
}

func (w *fakeWriter) writeOverLimit(_ context.Context, fields []overField) error {
	if w.failOverLimit > 0 {
		w.failOverLimit--
		return errors.New("insert failed")
	}
	w.overLimit = append(w.overLimit, fields...)
	return nil
}

func (w *fakeWriter) readOverLimit(_ context.Context, since uint64) ([]overField, error) {
	w.since = since
	if w.failRead {
		return nil, errors.New("read failed")
	}
	fields := make([]overField, 0, len(w.inDatabase))
	for _, k := range w.inDatabase {
		fields = append(fields, overField{key: k, day: w.inDatabaseDay})
	}
	return fields, nil
}

func (w *fakeWriter) writeKeys(ctx context.Context, keys []fieldKey, _ time.Time) error {
	if w.waiting != nil {
		close(w.waiting)
		w.waiting = nil
		<-ctx.Done()
		return ctx.Err()
	}
	if w.failKeys > 0 {
		w.failKeys--
		return errors.New("insert failed")
	}
	w.keys = append(w.keys, keys...)
	return nil
}

func (w *fakeWriter) writeValues(_ context.Context, rows []row, _ time.Time) error {
	if w.beforeRows != nil {
		w.beforeRows()
	}
	if during := w.duringRows; during != nil {
		w.duringRows = nil
		during()
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.valueInserts++
	if w.failRows > 0 {
		w.failRows--
		if w.beforeFailedRows != nil {
			w.beforeFailedRows()
		}
		return errors.New("insert failed")
	}
	w.rows = append(w.rows, rows...)
	return nil
}

// takeKeys flushes the keys of e and returns the keys written since the last
// call, as sorted lines of context, name and data type.
func (w *fakeWriter) takeKeys(e *Writer) []string {
	e.flushKeys(context.Background(), keysFlushTimeout)
	out := make([]string, 0, len(w.keys))
	for _, k := range w.keys {
		out = append(out, k.ctx.String()+" "+k.name+" "+k.dataType.String())
	}
	w.keys = nil
	sort.Strings(out)
	return out
}

func newTestWriter(t *testing.T, set Settings) (*Writer, *fakeWriter) {
	t.Helper()
	set.Logger = zap.NewNop()
	set.Telemetry = componenttest.NewNopTelemetrySettings()
	rows := &fakeWriter{}
	e, err := newWriter(DefaultConfig(), set, rows)
	require.NoError(t, err)
	t.Cleanup(e.Shutdown)
	return e, rows
}

func logsOf(t *testing.T, resource, attrs map[string]any) plog.Logs {
	t.Helper()
	ld := plog.NewLogs()
	rl := ld.ResourceLogs().AppendEmpty()
	require.NoError(t, rl.Resource().Attributes().FromRaw(resource))
	require.NoError(t, rl.ScopeLogs().AppendEmpty().LogRecords().AppendEmpty().Attributes().FromRaw(attrs))
	return ld
}

func TestLogKeysHaveTheStoredDataTypes(t *testing.T) {
	e, w := newTestWriter(t, Settings{Signal: pipeline.SignalLogs})
	ld := logsOf(t, map[string]any{"service.name": "checkout", "process.pid": int64(7)}, map[string]any{
		"http.method": "GET",
		"http.status": int64(200),
		"duration":    0.25,
		"retried":     true,
		"empty":       "",
		"ratio":       math.NaN(),
		"long":        strings.Repeat("x", 1000),
		"http":        map[string]any{"route": "/cart"},
	})
	sl := ld.ResourceLogs().At(0).ScopeLogs().At(0)
	sl.Scope().SetName("otel-go")
	sl.Scope().Attributes().PutInt("library.major", 2)
	lr := sl.LogRecords().At(0)
	lr.SetSeverityText("ERROR")
	lr.SetSeverityNumber(plog.SeverityNumberError)
	lr.SetEventName("order.placed")
	e.WriteLogs(context.Background(), ld)
	assert.Equal(t, []string{
		"attribute duration float64",
		"attribute empty string",
		"attribute http string",
		"attribute http.method string",
		"attribute http.status float64",
		"attribute long string",
		"attribute ratio float64",
		"attribute retried bool",
		"log event_name string",
		"log severity_number int64",
		"log severity_text string",
		"resource process.pid string",
		"resource service.name string",
		"scope library.major string",
		"scope scope_name string",
	}, w.takeKeys(e), "a key needs no value that can be stored; a map is one JSON string, and resource and scope fields are strings")
}

// The logs exporter takes the original body and the log id out of the
// attributes of a record before it stores them. Each attribute with the
// internal prefix is left out, so a new one needs no change here.
func TestLogKeysLeaveOutTheInternalAttributes(t *testing.T) {
	e, w := newTestWriter(t, Settings{Signal: pipeline.SignalLogs})
	e.WriteLogs(context.Background(), logsOf(t, map[string]any{"service.name": "checkout"}, map[string]any{
		"signoz.__internal__.original_body": "order placed",
		"signoz.__internal__.log_id":        "2ZqXkYh0Jv3mP7cRt9wL1sNbA4e",
		"signoz.__internal__.pipeline_step": int64(3),
		"http.method":                       "GET",
	}))
	assert.Equal(t, []string{
		"attribute http.method string",
		"resource service.name string",
	}, w.takeKeys(e))
}

// The traces exporter stores a map attribute of a span as one attribute for
// each leaf, and the attributes of events and resources as strings.
func TestSpanKeysHaveTheStoredNames(t *testing.T) {
	e, w := newTestWriter(t, Settings{Signal: pipeline.SignalTraces})
	td := ptrace.NewTraces()
	rs := td.ResourceSpans().AppendEmpty()
	rs.Resource().Attributes().PutStr("service.name", "checkout")
	ss := rs.ScopeSpans().AppendEmpty()
	ss.Scope().SetName("otel-go")
	span := ss.Spans().AppendEmpty()
	span.SetKind(ptrace.SpanKindServer)
	require.NoError(t, span.Attributes().FromRaw(map[string]any{
		"http.method": "GET",
		"http":        map[string]any{"route": "/cart", "codes": []any{int64(200), "x"}, "tls": map[string]any{"ok": true}},
		"tags":        []any{"a", "b"},
	}))
	ev := span.Events().AppendEmpty()
	ev.SetName("exception")
	require.NoError(t, ev.Attributes().FromRaw(map[string]any{"exception.code": int64(7), "detail": map[string]any{"a": "b"}}))
	e.WriteTraces(context.Background(), td)
	assert.Equal(t, []string{
		"attribute http.codes.0 float64",
		"attribute http.codes.1 string",
		"attribute http.method string",
		"attribute http.route string",
		"attribute http.tls.ok bool",
		"attribute tags string",
		"event detail string",
		"event exception.code string",
		"event name string",
		"resource service.name string",
		"scope scope.name string",
		"span has_error bool",
		"span http_method string",
		"span is_remote string",
		"span kind int64",
		"span kind_string string",
		"span name string",
		"span status_code int64",
		"span status_code_string string",
	}, w.takeKeys(e))
}

// The traces exporter stores a map attribute of a resource as one string
// attribute for each leaf.
func TestTraceResourceMapKeysHaveTheStoredNames(t *testing.T) {
	e, w := newTestWriter(t, Settings{Signal: pipeline.SignalTraces})
	td := ptrace.NewTraces()
	rs := td.ResourceSpans().AppendEmpty()
	require.NoError(t, rs.Resource().Attributes().FromRaw(map[string]any{
		"service.name": "checkout",
		"deployment": map[string]any{
			"tier":     "canary",
			"replicas": int64(1234567),
			"canary":   true,
			"zones":    []any{"a", "b"},
			"owner":    map[string]any{"team": "payments"},
		},
	}))
	rs.ScopeSpans().AppendEmpty().Spans().AppendEmpty()
	e.WriteTraces(context.Background(), td)
	var keys []string
	for _, k := range w.takeKeys(e) {
		if strings.HasPrefix(k, "resource ") {
			keys = append(keys, k)
		}
	}
	assert.Equal(t, []string{
		"resource deployment.canary string",
		"resource deployment.owner.team string",
		"resource deployment.replicas string",
		"resource deployment.tier string",
		"resource deployment.zones.0 string",
		"resource deployment.zones.1 string",
		"resource service.name string",
	}, keys)
}

func TestBodyKeysHaveTheTypesOfTheJSONWriter(t *testing.T) {
	e, w := newTestWriter(t, Settings{Signal: pipeline.SignalLogs, BodyJSON: &BodyJSONLimits{MaxDepthTraverse: 22, MaxArrayElementsAllowed: 100, MaxKeysAtLevel: 1024}})
	ld := logsOf(t, map[string]any{"service.name": "checkout"}, nil)
	require.NoError(t, ld.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().At(0).Body().SetEmptyMap().FromRaw(map[string]any{
		"message": "order placed",
		"user":    map[string]any{"plan": "pro", "seats": int64(4)},
		"items":   []any{map[string]any{"sku": "a1"}},
		"tags":    []any{"x", "y"},
		"mixed":   []any{"x", int64(2)},
	}))
	e.WriteLogs(context.Background(), ld)
	assert.Equal(t, []string{
		"body items []json",
		"body items[].sku string",
		"body message string",
		"body mixed []dynamic",
		"body tags []string",
		"body user.plan string",
		"body user.seats int64",
		"resource service.name string",
	}, w.takeKeys(e))

	e, w = newTestWriter(t, Settings{Signal: pipeline.SignalLogs})
	e.WriteLogs(context.Background(), ld)
	assert.Equal(t, []string{"resource service.name string"}, w.takeKeys(e), "without the JSON config there are no body keys")
}

func TestBodyKeysLimits(t *testing.T) {
	deep := map[string]any{"leaf": "v"}
	for i := 0; i < 15; i++ {
		deep = map[string]any{"d": deep}
	}
	testCases := []struct {
		name   string
		body   any
		limits BodyJSONLimits
	}{
		{
			name:   "PathBelowDepthLimit",
			body:   deep,
			limits: BodyJSONLimits{MaxDepthTraverse: 22, MaxArrayElementsAllowed: 100, MaxKeysAtLevel: 1024},
		},
		{
			name:   "MapWithTooManyKeys",
			body:   map[string]any{"m": map[string]any{"a": "v", "b": "v", "c": "v"}},
			limits: BodyJSONLimits{MaxDepthTraverse: 22, MaxArrayElementsAllowed: 100, MaxKeysAtLevel: 2},
		},
		{
			name:   "LongArray",
			body:   map[string]any{"a": []any{1, 2, 3}},
			limits: BodyJSONLimits{MaxDepthTraverse: 22, MaxArrayElementsAllowed: 2, MaxKeysAtLevel: 1024},
		},
		{
			name:   "KeyThatLooksLikeAnID",
			body:   map[string]any{"0f8fad5b-d9cb-469f-a165-70867728950e": "v"},
			limits: BodyJSONLimits{MaxDepthTraverse: 22, MaxArrayElementsAllowed: 100, MaxKeysAtLevel: 1024},
		},
		{
			name:   "BodyThatIsNotAMap",
			body:   "plain text body",
			limits: BodyJSONLimits{MaxDepthTraverse: 22, MaxArrayElementsAllowed: 100, MaxKeysAtLevel: 1024},
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			body := pcommon.NewValueEmpty()
			require.NoError(t, body.FromRaw(testCase.body))
			assert.Empty(t, BodyKeys(body, testCase.limits))
		})
	}
}

func TestKeyIsWrittenOncePerDayAfterAnInsertThatPassed(t *testing.T) {
	e, w := newTestWriter(t, Settings{Signal: pipeline.SignalLogs})
	day := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	push := func(at time.Time) {
		e.now = func() time.Time { return at }
		e.WriteLogs(context.Background(), logsOf(t, map[string]any{"service.name": "checkout"}, map[string]any{"http.method": "GET"}))
	}
	keys := []string{"attribute http.method string", "resource service.name string"}

	w.failKeys = 1
	push(day)
	assert.Empty(t, w.takeKeys(e), "the insert failed")
	assert.Equal(t, keys, w.takeKeys(e), "the keys of a failed insert are inserted again, with no new record")

	push(day.Add(time.Hour))
	assert.Empty(t, w.takeKeys(e), "the keys have their row of today")

	push(day.Add(12*time.Hour + time.Second))
	assert.Equal(t, keys, w.takeKeys(e), "a new day writes each key again")
}

// When the list of waiting keys is full, a key is not queued. The count shows
// it, and the key is queued at its next record with room.
func TestKeyThatIsNotQueuedIsCounted(t *testing.T) {
	e, w := newTestWriter(t, Settings{Signal: pipeline.SignalLogs})
	for i := uint64(1); len(e.keys.pending) < maxPendingKeys; i++ {
		e.keys.pending[i] = fieldKey{}
	}
	k := fieldKey{ctx: contextAttribute, dataType: typeString, name: "http.method"}
	e.keys.see(k.id(), k)
	assert.Equal(t, 1, e.keys.notQueued)
	clear(e.keys.pending)
	e.keys.see(k.id(), k)
	assert.Equal(t, []string{"attribute http.method string"}, w.takeKeys(e))
}

func TestKeysThatWaitAreInsertedAtShutdown(t *testing.T) {
	e, w := newTestWriter(t, Settings{Signal: pipeline.SignalLogs})
	e.Start()
	e.WriteLogs(context.Background(), logsOf(t, map[string]any{"service.name": "checkout"}, map[string]any{"http.method": "GET"}))
	e.Shutdown()
	assert.Len(t, w.keys, 2)
}

func TestShutdownStopsAKeyFlushThatWaitsForTheServer(t *testing.T) {
	e, w := newTestWriter(t, Settings{Signal: pipeline.SignalLogs})
	waiting := make(chan struct{})
	w.waiting = waiting
	e.Start()
	e.WriteLogs(context.Background(), logsOf(t, map[string]any{"service.name": "checkout"}, map[string]any{"http.method": "GET"}))
	e.keysNow <- struct{}{}
	<-waiting

	start := time.Now()
	e.Shutdown()
	assert.Less(t, time.Since(start), keysStopTimeout)
	assert.Len(t, w.keys, 2, "the last flush inserts the keys of the flush that was stopped")
}
