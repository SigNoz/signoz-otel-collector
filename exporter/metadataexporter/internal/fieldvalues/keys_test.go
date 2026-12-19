package fieldvalues

import (
	"context"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/ptrace"
	"go.opentelemetry.io/collector/pipeline"

	"github.com/SigNoz/signoz-otel-collector/exporter/metadataexporter/internal/fieldvaluestest"
)

// The expected keys of the tests of logs and traces in this file are those
// of the key writer on main.

func newKeysWriter(t *testing.T, set Settings) (*Writer, *fakeWriter) {
	t.Helper()
	return newTestExporterWith(t, testConfig(), set, &fakeWriter{})
}

func keyLogs(resource, attrs map[string]any) plog.Logs {
	return logsOf(resource, logRecord{"10:00", attrs})
}

func TestLogKeysHaveTheStoredDataTypes(t *testing.T) {
	e, w := newKeysWriter(t, Settings{Signal: pipeline.SignalLogs})
	ld := keyLogs(map[string]any{"service.name": "checkout", "process.pid": int64(7)}, map[string]any{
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
	require.NoError(t, e.WriteLogs(context.Background(), ld))
	assert.Equal(t, []string{
		"attribute duration float64",
		"attribute empty string",
		"attribute http string",
		"attribute http.method string",
		"attribute http.status float64",
		"attribute long string",
		"attribute ratio float64",
		"attribute retried bool",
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
	e, w := newKeysWriter(t, Settings{Signal: pipeline.SignalLogs})
	require.NoError(t, e.WriteLogs(context.Background(), keyLogs(map[string]any{"service.name": "checkout"}, map[string]any{
		"signoz.__internal__.original_body": "order placed",
		"signoz.__internal__.log_id":        "2ZqXkYh0Jv3mP7cRt9wL1sNbA4e",
		"signoz.__internal__.pipeline_step": int64(3),
		"http.method":                       "GET",
	})))
	assert.Equal(t, []string{
		"attribute http.method string",
		"resource service.name string",
	}, w.takeKeys(e))
}

// The traces exporter stores a map attribute of a span as one attribute for
// each leaf, and the attributes of events and resources as strings.
func TestSpanKeysHaveTheStoredNames(t *testing.T) {
	e, w := newKeysWriter(t, Settings{Signal: pipeline.SignalTraces})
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
	require.NoError(t, e.WriteTraces(context.Background(), td))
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
	e, w := newKeysWriter(t, Settings{Signal: pipeline.SignalTraces})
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
	require.NoError(t, e.WriteTraces(context.Background(), td))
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
	e, w := newKeysWriter(t, Settings{Signal: pipeline.SignalLogs, BodyJSON: &BodyJSONLimits{MaxDepthTraverse: 22, MaxArrayElementsAllowed: 100, MaxKeysAtLevel: 1024}})
	ld := keyLogs(map[string]any{"service.name": "checkout"}, nil)
	require.NoError(t, ld.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().At(0).Body().SetEmptyMap().FromRaw(map[string]any{
		"message": "order placed",
		"user":    map[string]any{"plan": "pro", "seats": int64(4)},
		"items":   []any{map[string]any{"sku": "a1"}},
		"tags":    []any{"x", "y"},
		"mixed":   []any{"x", int64(2)},
	}))
	require.NoError(t, e.WriteLogs(context.Background(), ld))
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

	e, w = newKeysWriter(t, Settings{Signal: pipeline.SignalLogs})
	require.NoError(t, e.WriteLogs(context.Background(), ld))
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
	e, w := newKeysWriter(t, Settings{Signal: pipeline.SignalLogs})
	day := testDay
	push := func(at time.Time) {
		setNow(e, at)
		require.NoError(t, e.WriteLogs(context.Background(), logsAt(at, map[string]any{"service.name": "checkout"}, map[string]any{"http.method": "GET"})))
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
	e, w := newTestExporter(t, testConfig(), pipeline.SignalLogs)
	ks := e.state.keys
	for i := uint64(1); len(ks.pending) < maxPendingKeys; i++ {
		ks.pending[i] = fieldKey{}
	}
	p := stringPair(contextAttribute, "http.method", "GET")
	ks.see(&p, emptyNameHash, "")
	assert.Equal(t, 1, ks.notQueued)
	clear(ks.pending)
	ks.see(&p, emptyNameHash, "")
	assert.Equal(t, []string{"attribute http.method string"}, w.takeKeys(e))
}

func TestMetricKeysHaveTheMetricName(t *testing.T) {
	e, w := newTestExporter(t, testConfig(), pipeline.SignalMetrics)
	require.NoError(t, e.WriteMetrics(context.Background(), testMetrics()))
	assert.Equal(t, []string{
		"http_requests attribute code string",
		"http_requests attribute method string",
		"http_requests resource k8s.pod.name string",
		"http_requests resource service.name string",
		"http_requests scope library.lang string",
		"latency.count attribute route string",
		"latency.count resource k8s.pod.name string",
		"latency.count resource service.name string",
		"latency.count scope library.lang string",
		"resource k8s.pod.name string",
		"resource service.name string",
	}, w.takeKeys(e))
}

// The key list does not depend on the limits of the values, on the memory, or
// on a failed insert.
func TestKeysAreTheSameWithSmallAndLargeLimits(t *testing.T) {
	small := testConfig()
	small.Limits.MaxRecordFieldValues = 1
	small.Limits.MaxTopLevelFieldValues = 1
	small.Limits.MaxMetricLabelValues = 1
	small.Limits.MaxResourceFieldValues = 1
	small.Limits.MaxValueBytes = 1
	small.Limits.MaxFieldsPerSignal = 1
	small.Limits.MaxSetsPerResource = 1
	small.Limits.MaxOutsidePairsPerResource = 1
	large := testConfig()
	large.Cache.MaxBytes = 256 << 20

	for _, signal := range []pipeline.Signal{pipeline.SignalLogs, pipeline.SignalTraces, pipeline.SignalMetrics} {
		t.Run(signal.String(), func(t *testing.T) {
			var want []string
			for i, cfg := range []Config{large, small} {
				e, w := newTestExporter(t, cfg, signal)
				if i == 1 {
					w.fail, w.failKeys = 2, 1
				}
				gen := fieldvaluestest.NewGenerator(9, testDay)
				for batch := 0; batch < 5; batch++ {
					switch signal {
					case pipeline.SignalLogs:
						require.NoError(t, e.WriteLogs(context.Background(), gen.Logs(500)))
					case pipeline.SignalTraces:
						require.NoError(t, e.WriteTraces(context.Background(), gen.Traces(500)))
					case pipeline.SignalMetrics:
						require.NoError(t, e.WriteMetrics(context.Background(), gen.Metrics(500)))
					}
					if i == 1 && batch == 0 {
						// No key cache room: every set and pair is left out.
						e.mu.Lock()
						e.state.cache.limit = [2]int{}
						e.mu.Unlock()
					}
				}
				keys := w.takeKeys(e)
				keys = append(keys, w.takeKeys(e)...)
				require.NotEmpty(t, keys)
				if i == 0 {
					want = keys
					continue
				}
				assert.ElementsMatch(t, want, keys)
			}
		})
	}
}

func TestKeysThatWaitAreInsertedAtShutdown(t *testing.T) {
	e, w := newKeysWriter(t, Settings{Signal: pipeline.SignalLogs})
	e.Start()
	require.NoError(t, e.WriteLogs(context.Background(), keyLogs(map[string]any{"service.name": "checkout"}, map[string]any{"http.method": "GET"})))
	require.NoError(t, e.Shutdown())
	assert.Len(t, w.keys, 2)
}

func TestShutdownStopsAKeyFlushThatWaitsForTheServer(t *testing.T) {
	e, w := newKeysWriter(t, Settings{Signal: pipeline.SignalLogs})
	waiting := make(chan struct{})
	w.waiting = waiting
	e.Start()
	require.NoError(t, e.WriteLogs(context.Background(), keyLogs(map[string]any{"service.name": "checkout"}, map[string]any{"http.method": "GET"})))
	e.keysNow <- struct{}{}
	<-waiting

	start := time.Now()
	require.NoError(t, e.Shutdown())
	assert.Less(t, time.Since(start), keysStopTimeout)
	assert.Len(t, w.keys, 2, "the last flush inserts the keys of the flush that was stopped")
}
