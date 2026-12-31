package fieldvalues

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/ptrace"
	"go.opentelemetry.io/collector/pipeline"

	"github.com/SigNoz/signoz-otel-collector/utils/fingerprint"
)

// logsWith gives the logs of one resource, with one record for each map of
// attributes.
func logsWith(t *testing.T, resource map[string]any, records ...map[string]any) plog.Logs {
	t.Helper()
	ld := plog.NewLogs()
	rl := ld.ResourceLogs().AppendEmpty()
	require.NoError(t, rl.Resource().Attributes().FromRaw(resource))
	lrs := rl.ScopeLogs().AppendEmpty().LogRecords()
	for _, attrs := range records {
		require.NoError(t, lrs.AppendEmpty().Attributes().FromRaw(attrs))
	}
	return ld
}

func rowValue(r row) string {
	if r.str != "" {
		return r.str
	}
	return strconv.FormatFloat(r.num, 'g', -1, 64)
}

// takeSets returns the rows of the fields of records written since the last
// call, as one sorted line for each set of a resource. A field that is not
// an attribute has its context before its name. A pair that is not in the
// hash of the set ends with a star, and the line of the overflow set of a
// resource starts with the word.
func (w *fakeWriter) takeSets() []string {
	type set struct{ resource, id uint64 }
	pairs := map[set][]string{}
	for _, r := range w.rows {
		if r.attrsHash == 0 {
			continue
		}
		pair := r.key.name + "=" + rowValue(r)
		if r.key.ctx != contextAttribute {
			pair = r.key.ctx.String() + ":" + pair
		}
		if !r.inHash {
			pair += "*"
		}
		id := set{r.resourceHash, r.attrsHash}
		pairs[id] = append(pairs[id], pair)
	}
	w.rows = nil
	var lines []string
	for id, set := range pairs {
		sort.Strings(set)
		line := "{" + strings.Join(set, ", ") + "}"
		if id.id == overflowSet {
			line = "overflow" + line
		}
		lines = append(lines, line)
	}
	sort.Strings(lines)
	return lines
}

func TestSetIsWrittenOneTimeInAWindow(t *testing.T) {
	e, w := newTestWriter(t, Settings{Signal: pipeline.SignalLogs})
	resource := map[string]any{"service.name": "checkout", "k8s.pod.name": "checkout-7f9c"}
	day := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	push := func(at time.Time) []string {
		e.now = func() time.Time { return at }
		e.WriteLogs(context.Background(), logsWith(t, resource,
			map[string]any{"http.method": "GET", "http.route": "/cart", "http.status": int64(200)},
			map[string]any{"http.status": int64(200), "http.route": "/cart", "http.method": "GET"},
			map[string]any{"http.method": "POST", "http.route": "/cart", "http.status": int64(200)},
		))
		for _, r := range w.rows {
			assert.Equal(t, fingerprint.FingerprintHash(resource), r.resourceHash, "each row has the id of its resource")
		}
		return w.takeSets()
	}
	want := []string{
		"{http.method=GET, http.route=/cart, http.status=200}",
		"{http.method=POST, http.route=/cart, http.status=200}",
	}

	w.failRows = 1
	assert.Empty(t, push(day), "the insert failed")
	assert.Empty(t, push(day.Add(keysFlushInterval-time.Millisecond)))
	assert.Equal(t, 1, w.valueInserts, "no insert in the time after a failed insert")

	assert.Equal(t, want, push(day.Add(keysFlushInterval)), "records with the same pairs are one set")
	assert.Empty(t, push(day.Add(time.Hour)), "the sets have their rows of the window")
	assert.Equal(t, want, push(day.Add(12*time.Hour+time.Second)), "a new day writes the sets again")
}

func TestKeysAreRecordedInTheTimeAfterAFailedInsert(t *testing.T) {
	e, w := newTestWriter(t, Settings{Signal: pipeline.SignalLogs})
	w.failRows = 1
	e.WriteLogs(context.Background(), logsWith(t, map[string]any{"service.name": "checkout"}, map[string]any{"http.method": "GET"}))
	w.takeKeys(e)
	e.WriteLogs(context.Background(), logsWith(t, map[string]any{"cloud.region": "eu-west-1"}, map[string]any{"db.system": "redis"}))
	assert.Equal(t, []string{"attribute db.system string", "resource cloud.region string"}, w.takeKeys(e))
	assert.Empty(t, w.rows)
}

// A reader asks for the values of a field by its key, so a row must have
// the context, the name and the data type of the key. A field with no value
// that is stored has no row and is not a part of the set.
func TestValueRowsOfLogsHaveTheKeyOfTheirField(t *testing.T) {
	e, w := newTestWriter(t, Settings{Signal: pipeline.SignalLogs, BodyJSON: &BodyJSONLimits{MaxDepthTraverse: 22, MaxArrayElementsAllowed: 100, MaxKeysAtLevel: 1024}})
	push := func(empty string, ratio float64, long string, message string) []string {
		ld := logsOf(t, map[string]any{"service.name": "checkout"}, map[string]any{
			"http.method": "GET",
			"http.status": int64(200),
			"duration":    0.25,
			"retried":     true,
			"empty":       empty,
			"ratio":       ratio,
			"long":        long,
			"http":        map[string]any{"route": "/cart"},
		})
		sl := ld.ResourceLogs().At(0).ScopeLogs().At(0)
		sl.Scope().SetName("otel-go")
		sl.Scope().Attributes().PutInt("library.major", 2)
		lr := sl.LogRecords().At(0)
		if long == "" {
			lr.Attributes().Remove("long")
		}
		lr.SetSeverityText("ERROR")
		lr.SetSeverityNumber(plog.SeverityNumberError)
		lr.SetEventName("order.placed")
		require.NoError(t, lr.Body().SetEmptyMap().FromRaw(map[string]any{
			"message": message,
			"user":    map[string]any{"plan": "pro", "seats": int64(4)},
			"items":   []any{map[string]any{"sku": "a1"}, map[string]any{"sku": "a2"}},
			"tags":    []any{"x", "y"},
			"mixed":   []any{"x", int64(2)},
			"paid":    true,
			"price":   9.5,
		}))
		e.WriteLogs(context.Background(), ld)
		var lines []string
		sets := map[uint64]struct{}{}
		for _, r := range w.rows {
			if r.attrsHash == 0 {
				continue
			}
			value := strconv.Quote(r.str)
			if r.str == "" {
				value = strconv.FormatFloat(r.num, 'g', -1, 64)
			}
			lines = append(lines, r.key.ctx.String()+" "+r.key.name+" "+r.key.dataType.String()+" = "+value)
			sets[r.attrsHash] = struct{}{}
			assert.True(t, r.inHash)
		}
		w.rows = nil
		assert.LessOrEqual(t, len(sets), 1)
		sort.Strings(lines)
		return lines
	}

	assert.Equal(t, []string{
		`attribute duration float64 = 0.25`,
		`attribute http.method string = "GET"`,
		`attribute http.status float64 = 200`,
		`attribute retried bool = "true"`,
		`body items[].sku string = "a1"`,
		`body items[].sku string = "a2"`,
		`body mixed []dynamic = "x"`,
		`body mixed []dynamic = 2`,
		`body paid bool = "true"`,
		`body price float64 = 9.5`,
		`body tags []string = "x"`,
		`body tags []string = "y"`,
		`body user.plan string = "pro"`,
		`body user.seats int64 = 4`,
		`log event_name string = "order.placed"`,
		`log severity_number int64 = 17`,
		`log severity_text string = "ERROR"`,
		`scope library.major string = "2"`,
		`scope scope_name string = "otel-go"`,
	}, push("", math.NaN(), strings.Repeat("x", maxValueBytes+1), "order 1 placed"), "an empty value, a long value, NaN, a map and the message have no row")
	keys := w.takeKeys(e)
	for _, key := range []string{"attribute empty string", "attribute ratio float64", "attribute long string", "attribute http string", "body message string", "body items []json"} {
		assert.Contains(t, keys, key)
	}

	assert.Empty(t, push("", math.Inf(1), strings.Repeat("y", maxValueBytes+1), "order 2 placed"), "the record has the same set")
	assert.Empty(t, push("", math.Inf(-1), "", "order 3 placed"), "also with no such field")
}

func TestValueRowsOfSpansHaveTheStoredNamesAndEventsAreOutsideTheSet(t *testing.T) {
	e, w := newTestWriter(t, Settings{Signal: pipeline.SignalTraces})
	push := func(name string, exceptions ...string) []string {
		td := ptrace.NewTraces()
		rs := td.ResourceSpans().AppendEmpty()
		rs.Resource().Attributes().PutStr("service.name", "checkout")
		ss := rs.ScopeSpans().AppendEmpty()
		ss.Scope().SetName("otel-go")
		span := ss.Spans().AppendEmpty()
		span.SetName(name)
		span.SetKind(ptrace.SpanKindServer)
		span.Status().SetCode(ptrace.StatusCodeError)
		require.NoError(t, span.Attributes().FromRaw(map[string]any{"http.method": "GET", "http": map[string]any{"route": "/cart", "codes": []any{int64(200)}}}))
		for _, exception := range exceptions {
			ev := span.Events().AppendEmpty()
			ev.SetName("exception")
			ev.Attributes().PutStr("exception.type", exception)
			ev.Attributes().PutInt("exception.code", 7)
		}
		e.WriteTraces(context.Background(), td)
		return w.takeSets()
	}

	assert.Equal(t, []string{
		"{event:exception.code=7*, event:exception.type=Refused*, event:exception.type=Timeout*, event:name=exception*, " +
			"http.codes.0=200, http.method=GET, http.route=/cart, scope:scope.name=otel-go, span:has_error=true, span:http_method=GET, span:is_remote=unknown, " +
			"span:kind=2, span:kind_string=Server, span:name=GET /cart, span:status_code=2, span:status_code_string=Error}",
	}, push("GET /cart", "Timeout", "Refused"), "the fields of the events of one span are not deduplicated")

	assert.Empty(t, push("GET /cart", "Timeout"), "spans that differ only in their events have one set")

	assert.Equal(t, []string{
		"{event:exception.type=Canceled*, http.codes.0=200, http.method=GET, http.route=/cart, scope:scope.name=otel-go, span:has_error=true, span:http_method=GET, span:is_remote=unknown, " +
			"span:kind=2, span:kind_string=Server, span:name=GET /checkout, span:status_code=2, span:status_code_string=Error}",
	}, push("GET /checkout", "Timeout", "Canceled"), "a field of an event is written one time for its resource")
}

// A field of an event has the same limit of values. It is counted when a
// pair of it is new for its resource.
func TestScopeFieldsHaveTheNameAndTheVersionOfTheScope(t *testing.T) {
	scopeRows := func(w *fakeWriter) []string {
		var rows []string
		for _, r := range w.rows {
			if r.key.ctx == contextScope {
				rows = append(rows, r.key.name+"="+r.str)
			}
		}
		sort.Strings(rows)
		return rows
	}

	t.Run("Traces", func(t *testing.T) {
		e, w := newTestWriter(t, Settings{Signal: pipeline.SignalTraces})
		td := ptrace.NewTraces()
		rs := td.ResourceSpans().AppendEmpty()
		rs.Resource().Attributes().PutStr("service.name", "checkout")
		ss := rs.ScopeSpans().AppendEmpty()
		ss.Scope().SetName("otel-go")
		ss.Scope().SetVersion("1.2.0")
		require.NoError(t, ss.Scope().Attributes().FromRaw(map[string]any{"scope.name": "custom", "scope.version": "9", "name": "short", "lang": "go"}))
		ss.Spans().AppendEmpty().SetName("GET /cart")
		e.WriteTraces(context.Background(), td)
		assert.Equal(t, []string{"lang=go", "name=short", "scope.name=otel-go", "scope.version=1.2.0"}, scopeRows(w))
		assert.Contains(t, w.takeKeys(e), "scope scope.name string")
	})

	t.Run("Logs", func(t *testing.T) {
		e, w := newTestWriter(t, Settings{Signal: pipeline.SignalLogs})
		ld := logsOf(t, map[string]any{"service.name": "checkout"}, map[string]any{"http.method": "GET"})
		scope := ld.ResourceLogs().At(0).ScopeLogs().At(0).Scope()
		scope.SetName("com.shop.Cart")
		scope.SetVersion("4.1")
		require.NoError(t, scope.Attributes().FromRaw(map[string]any{"scope_name": "a", "scope.name": "b", "name": "c", "version": "d", "lang": "java"}))
		e.WriteLogs(context.Background(), ld)
		assert.Equal(t, []string{"lang=java", "scope_name=com.shop.Cart", "scope_version=4.1"}, scopeRows(w))
		assert.Contains(t, w.takeKeys(e), "scope name string", "the attribute keeps its key")
	})
}

func TestEventFieldOverItsLimitKeepsASample(t *testing.T) {
	e, w := newTestWriter(t, Settings{Signal: pipeline.SignalTraces})
	e.records.limit = 2
	td := ptrace.NewTraces()
	rs := td.ResourceSpans().AppendEmpty()
	rs.Resource().Attributes().PutStr("service.name", "checkout")
	span := rs.ScopeSpans().AppendEmpty().Spans().AppendEmpty()
	for _, message := range []string{"m1", "m2", "m3", "m4", "m5", "m6", "m7", "m8"} {
		span.Events().AppendEmpty().Attributes().PutStr("exception.message", message)
	}
	e.WriteTraces(context.Background(), td)
	var messages []string
	for _, r := range w.rows {
		if r.key.name == "exception.message" {
			messages = append(messages, r.str)
		}
	}
	assert.Equal(t, []string{"m1", "m2", "m3", "m4", "m5", "m6"}, messages, "the third value passes the limit, and the sample has limit + 1 values")
}

// A field with more values in a day than its limit leaves the hash of the
// sets: each of its values would be a new set. The store keeps limit + 1 of
// its values of a day.
func TestFieldOverItsLimitLeavesTheSetsAndKeepsASample(t *testing.T) {
	e, w := newTestWriter(t, Settings{Signal: pipeline.SignalLogs})
	e.records.limit = 2
	noon := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	push := func(at time.Time, users ...string) []string {
		e.now = func() time.Time { return at }
		var records []map[string]any
		for _, user := range users {
			records = append(records, map[string]any{"http.method": "GET", "user.id": user})
		}
		e.WriteLogs(context.Background(), logsWith(t, map[string]any{"service.name": "checkout"}, records...))
		return w.takeSets()
	}

	assert.Equal(t, []string{
		"{http.method=GET, user.id=u1}",
		"{http.method=GET, user.id=u2}",
		"{http.method=GET, user.id=u3*, user.id=u4*}",
	}, push(noon, "u1", "u2", "u3", "u4"), "the third value passes the limit")
	assert.Empty(t, push(noon.Add(time.Hour), "u4"))

	// The set without the field is written ahead for the next day at the
	// end of the day. The field must stay out of the hash on the next day,
	// or that set is not the set of the records of the next day. A sample
	// value is of its day, and is not written ahead.
	assert.Equal(t, []string{"{http.method=GET}"}, push(noon.Add(12*time.Hour-time.Millisecond), "u4"))
	assert.Equal(t, []string{"{user.id=u4*, user.id=u5*, user.id=u6*}"}, push(noon.Add(12*time.Hour+time.Second), "u4", "u5", "u6", "u7"), "the sample of the new day has limit + 1 values")
}

func TestSampleValuesOfAFailedInsertComeAgain(t *testing.T) {
	e, w := newTestWriter(t, Settings{Signal: pipeline.SignalLogs})
	e.records.limit = 2
	push := func() []string {
		e.WriteLogs(context.Background(), logsWith(t, map[string]any{"service.name": "checkout"},
			map[string]any{"user.id": "u1"}, map[string]any{"user.id": "u2"}, map[string]any{"user.id": "u3"}, map[string]any{"user.id": "u4"}))
		return w.takeSets()
	}
	w.failRows = 1
	assert.Empty(t, push())
	e.valuesRetryAt.Store(0)
	assert.Equal(t, []string{"{user.id=u1*, user.id=u2*, user.id=u3*}"}, push(), "the failed insert took no room of the sample")
}

// A field of the span or of the log itself stays in the hash for more
// values than an attribute.
func TestTopLevelFieldHasItsOwnLimit(t *testing.T) {
	e, w := newTestWriter(t, Settings{Signal: pipeline.SignalLogs})
	e.records.limit, e.records.topLevelLimit = 1, 3
	ld := logsWith(t, map[string]any{"service.name": "checkout"},
		map[string]any{"queue": "orders"}, map[string]any{"queue": "refunds"}, map[string]any{"queue": "refunds"}, map[string]any{"queue": "refunds"})
	for i, severity := range []string{"TRACE", "INFO", "WARN", "ERROR"} {
		ld.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().At(i).SetSeverityText(severity)
	}
	e.WriteLogs(context.Background(), ld)
	assert.Equal(t, []string{
		"{log:severity_text=ERROR*}",
		"{log:severity_text=INFO, queue=refunds*}",
		"{log:severity_text=TRACE, queue=orders}",
		"{log:severity_text=WARN}",
	}, w.takeSets())
}

// The fields of a resource can have more combinations of values than a
// store can hold. Past the limit, each pair is written one time for the
// resource, in its overflow set.
func TestResourceAtItsLimitOfSetsWritesToItsOverflowSet(t *testing.T) {
	e, w := newTestWriter(t, Settings{Signal: pipeline.SignalLogs})
	e.maxSets = 2
	push := func(service string, paths ...string) []string {
		var records []map[string]any
		for _, path := range paths {
			records = append(records, map[string]any{"http.method": "GET", "url.path": path})
		}
		e.WriteLogs(context.Background(), logsWith(t, map[string]any{"service.name": service}, records...))
		return w.takeSets()
	}

	assert.Equal(t, []string{
		"overflow{http.method=GET*, url.path=/c*, url.path=/d*}",
		"{http.method=GET, url.path=/a}",
		"{http.method=GET, url.path=/b}",
	}, push("checkout", "/a", "/b", "/c", "/d"))
	assert.Equal(t, []string{"overflow{url.path=/e*}"}, push("checkout", "/a", "/c", "/e"))
	assert.Equal(t, []string{"{http.method=GET, url.path=/c}"}, push("cart", "/c"), "another resource has its own count")
}

func TestSetsOfAFailedInsertTakeNoPlaceOfTheLimit(t *testing.T) {
	e, w := newTestWriter(t, Settings{Signal: pipeline.SignalLogs})
	e.maxSets = 2
	push := func() []string {
		e.WriteLogs(context.Background(), logsWith(t, map[string]any{"service.name": "checkout"},
			map[string]any{"url.path": "/a"}, map[string]any{"url.path": "/b"}, map[string]any{"url.path": "/c"}))
		return w.takeSets()
	}
	w.failRows = 1
	assert.Empty(t, push())
	e.valuesRetryAt.Store(0)
	assert.Equal(t, []string{"overflow{url.path=/c*}", "{url.path=/a}", "{url.path=/b}"}, push())
}

// Two pushes can have the same new set in an insert at the same time. The
// set must take one place of the limit of its resource.
func TestSetOfTwoInsertsAtTheSameTimeIsCountedOneTime(t *testing.T) {
	e, w := newTestWriter(t, Settings{Signal: pipeline.SignalLogs})
	push := func(path string) {
		e.WriteLogs(context.Background(), logsWith(t, map[string]any{"service.name": "checkout"}, map[string]any{"url.path": path}))
	}
	push("/cart")
	w.duringRows = func() { push("/pay") }
	push("/pay")
	assert.Equal(t, 3, w.valueInserts)
	assert.EqualValues(t, 2, e.sets.Load().of(fingerprint.FingerprintHash(map[string]any{"service.name": "checkout"})).Load())
}

// The inserts of pushes at the same time end together when the server joins
// them into one flush. Each set must still take one place of the limit of
// its resource.
func TestSetOfInsertsThatEndTogetherIsCountedOneTime(t *testing.T) {
	e, w := newTestWriter(t, Settings{Signal: pipeline.SignalLogs})
	const pushers, sets = 8, 200
	for i := 0; i < sets; i++ {
		var arrived, done sync.WaitGroup
		release := make(chan struct{})
		w.beforeRows = func() {
			arrived.Done()
			<-release
		}
		arrived.Add(pushers)
		for p := 0; p < pushers; p++ {
			done.Add(1)
			go func() {
				defer done.Done()
				e.WriteLogs(context.Background(), logsWith(t, map[string]any{"service.name": "checkout"}, map[string]any{"url.path": fmt.Sprintf("/item/%d", i)}))
			}()
		}
		arrived.Wait()
		close(release)
		done.Wait()
	}
	assert.EqualValues(t, sets, e.sets.Load().of(fingerprint.FingerprintHash(map[string]any{"service.name": "checkout"})).Load())
}

func TestNumberFieldOverItsLimitLeavesTheSets(t *testing.T) {
	e, w := newTestWriter(t, Settings{Signal: pipeline.SignalLogs})
	var records []map[string]any
	for i := 1; i <= 1000; i++ {
		records = append(records, map[string]any{"http.method": "GET", "order.id": int64(i)})
	}
	e.WriteLogs(context.Background(), logsWith(t, map[string]any{"service.name": "checkout"}, records...))
	inSets, sample := 0, 0
	for _, r := range w.rows {
		switch {
		case r.key.name != "order.id":
		case r.inHash:
			inSets++
		default:
			sample++
		}
	}
	assert.InDelta(t, 64, inSets, 10, "the count is an estimate")
	assert.Equal(t, 65, sample)
}

// A push with many new rows inserts them in parts, so that it does not hold
// all of them at one time.
func TestPushWithManyNewRowsInsertsThemInParts(t *testing.T) {
	e, w := newTestWriter(t, Settings{Signal: pipeline.SignalLogs})
	const resources, attributes = 2200, 64
	ld := plog.NewLogs()
	for i := 0; i < resources; i++ {
		attrs := ld.ResourceLogs().AppendEmpty().Resource().Attributes()
		for j := 0; j < attributes; j++ {
			attrs.PutStr(fmt.Sprintf("label-%d", j), fmt.Sprintf("value-%d-%d", i, j))
		}
	}
	e.WriteLogs(context.Background(), ld)
	assert.Equal(t, 2, w.valueInserts)
	assert.Len(t, w.rows, resources*attributes)

	w.rows = nil
	e.WriteLogs(context.Background(), ld)
	assert.Empty(t, w.rows, "each part is marked as written")
}

func TestPushesAtTheSameTimeWriteEachSet(t *testing.T) {
	e, w := newTestWriter(t, Settings{Signal: pipeline.SignalLogs})
	e.records.limit = 20
	const pushers, records = 8, 50
	var wg sync.WaitGroup
	for p := 0; p < pushers; p++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < records; i++ {
				e.WriteLogs(context.Background(), logsWith(t, map[string]any{"service.name": "checkout"},
					map[string]any{"http.status": int64(200 + i%10), "request.id": fmt.Sprintf("r-%d-%d", p, i)}))
			}
		}()
	}
	wg.Wait()
	statuses, requests := map[float64]struct{}{}, map[string]struct{}{}
	for _, r := range w.rows {
		switch r.key.name {
		case "http.status":
			statuses[r.num] = struct{}{}
		case "request.id":
			requests[r.str] = struct{}{}
		}
	}
	assert.Len(t, statuses, 10, "each value of a field under its limit has a row")
	assert.True(t, e.records.get(fieldKey{ctx: contextAttribute, dataType: typeString, name: "request.id"}.id()).out.Load())
	assert.LessOrEqual(t, len(requests), 20+pushers*records/10, "the field over its limit has a part of its values")
}

// The counts of the values take memory for each field, so the count of the
// counted fields has a bound. A later field has its key and no values.
func TestFieldWithNoRoomForACountHasItsKeyOnly(t *testing.T) {
	e, w := newTestWriter(t, Settings{Signal: pipeline.SignalLogs})
	attrs := map[string]any{}
	for i := 0; i < maxCountedRecordFields; i++ {
		attrs[fmt.Sprintf("label-%d", i)] = "v"
	}
	e.WriteLogs(context.Background(), logsWith(t, map[string]any{"service.name": "checkout"}, attrs))
	e.WriteLogs(context.Background(), logsWith(t, map[string]any{"service.name": "checkout"}, map[string]any{"label-0": "w", "late.label": "w"}))
	assert.Contains(t, w.takeKeys(e), "attribute late.label string")
	require.Len(t, w.rows, 1+maxCountedRecordFields+1, "the row of the resource, a row for each counted field, and one of the second record")
	last := w.rows[len(w.rows)-1]
	assert.Equal(t, "label-0=w", last.key.name+"="+last.str)
}

// A JSON body can have more fields than a set can hold: each of its values
// would make a new set with a row for each field. Above the limit, no body
// field is in the hash, and each value is written one time for the resource.
func TestBodyWithManyValuesHasNoFieldInTheHash(t *testing.T) {
	testCases := []struct {
		name       string
		bodyFields int
		wantInHash bool
	}{
		{name: "BodyWith32Values_AllInTheHash", bodyFields: 32, wantInHash: true},
		{name: "BodyWith33Values_NoneInTheHash", bodyFields: 33, wantInHash: false},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			e, w := newTestWriter(t, Settings{Signal: pipeline.SignalLogs, BodyJSON: &BodyJSONLimits{MaxDepthTraverse: 22, MaxArrayElementsAllowed: 100, MaxKeysAtLevel: 1024}})
			body := map[string]any{}
			var pairs []string
			for i := 1; i <= testCase.bodyFields; i++ {
				body[fmt.Sprintf("f%02d", i)] = "v"
				pair := fmt.Sprintf("body:f%02d=v", i)
				if !testCase.wantInHash {
					pair += "*"
				}
				pairs = append(pairs, pair)
			}
			push := func(method string) []string {
				ld := logsOf(t, map[string]any{"service.name": "checkout"}, map[string]any{"http.method": method})
				require.NoError(t, ld.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().At(0).Body().SetEmptyMap().FromRaw(body))
				e.WriteLogs(context.Background(), ld)
				return w.takeSets()
			}
			assert.Equal(t, []string{"{" + strings.Join(pairs, ", ") + ", http.method=GET}"}, push("GET"))
			if testCase.wantInHash {
				assert.Equal(t, []string{"{" + strings.Join(pairs, ", ") + ", http.method=POST}"}, push("POST"), "a new set has a row for each of its fields")
			} else {
				assert.Equal(t, []string{"{http.method=POST}"}, push("POST"), "the resource has the rows of the body values already")
			}
		})
	}
}

// A body field that the rule of 32 values takes out of the hash is not over
// its limit. It has a row for each resource with the value, and its limit
// counts its values, not those rows.
func TestBodyFieldOutOfTheHashOfALargeBodyKeepsItsRows(t *testing.T) {
	e, w := newTestWriter(t, Settings{Signal: pipeline.SignalLogs, BodyJSON: &BodyJSONLimits{MaxDepthTraverse: 22, MaxArrayElementsAllowed: 100, MaxKeysAtLevel: 1024}})
	body := map[string]any{"retries": int64(3)}
	for i := 1; i <= 32; i++ {
		body[fmt.Sprintf("f%02d", i)] = "v"
	}
	for i := 0; i < 200; i++ {
		ld := logsOf(t, map[string]any{"service.name": fmt.Sprintf("svc-%d", i)}, map[string]any{"http.method": "GET"})
		require.NoError(t, ld.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().At(0).Body().SetEmptyMap().FromRaw(body))
		e.WriteLogs(context.Background(), ld)
	}
	rows := map[string]int{}
	for _, r := range w.rows {
		if r.key.ctx == contextBody {
			assert.False(t, r.inHash)
			rows[r.key.name]++
		}
	}
	assert.Len(t, rows, 33)
	for name, n := range rows {
		assert.Equal(t, 200, n, "%s has a row for each resource", name)
	}
	e.writeOverLimit(context.Background(), keysFlushTimeout)
	assert.Empty(t, w.overLimit, "200 resources with one value are not over the limit of 128, or of 64 for the number")

	w.rows = nil
	ld := logsOf(t, map[string]any{"service.name": "checkout"}, map[string]any{"http.method": "GET"})
	require.NoError(t, ld.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().At(0).Body().SetEmptyMap().FromRaw(map[string]any{"f01": "v", "retries": int64(3)}))
	e.WriteLogs(context.Background(), ld)
	assert.Equal(t, []string{"{body:f01=v, body:retries=3, http.method=GET}"}, w.takeSets(), "the fields are in the hash of a small body")
}

// A value with a line break is a text, and a value of white space only shows
// as nothing in a list. Such a value has no row. Its field has its key.
func TestValueThatIsNotAValueToFilterOnHasNoRow(t *testing.T) {
	e, w := newTestWriter(t, Settings{Signal: pipeline.SignalLogs})
	e.WriteLogs(context.Background(), logsOf(t,
		map[string]any{"service.name": "checkout", "host.banner": "line 1\nline 2", "host.note": " \t "},
		map[string]any{"http.method": "GET", "error.text": "at a\r\nat b", "padding": "  ", "user.name": " ada "}))
	rows := w.rows
	lines, _ := w.takeRows()
	assert.Equal(t, []string{"service.name=checkout"}, lines)
	w.rows = rows
	assert.Equal(t, []string{"{http.method=GET, user.name= ada }"}, w.takeSets(), "a value with other characters keeps its white space")
	assert.Equal(t, []string{
		"attribute error.text string",
		"attribute http.method string",
		"attribute padding string",
		"attribute user.name string",
		"resource host.banner string",
		"resource host.note string",
		"resource service.name string",
	}, w.takeKeys(e))
}
