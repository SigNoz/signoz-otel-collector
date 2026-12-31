package fieldvalues

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pipeline"
)

func TestFieldThatPassesItsLimitGetsARowForItsDay(t *testing.T) {
	e, w := newTestWriter(t, Settings{Signal: pipeline.SignalLogs})
	e.fields.limit, e.records.limit = 2, 2
	noon := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	e.now = func() time.Time { return noon }
	for _, n := range []string{"1", "2", "3", "4"} {
		e.WriteLogs(context.Background(), logsOf(t,
			map[string]any{"service.name": "svc-" + n, "k8s.pod.uid": "uid-" + n},
			map[string]any{"http.method": "GET", "user.id": "u" + n}))
	}
	want := []overField{
		{key: fieldKey{ctx: contextResource, dataType: typeString, name: "k8s.pod.uid"}, day: utcDay(noon)},
		{key: fieldKey{ctx: contextAttribute, dataType: typeString, name: "user.id"}, day: utcDay(noon)},
	}

	w.failOverLimit = 1
	e.writeOverLimit(context.Background(), keysFlushTimeout)
	assert.Empty(t, w.overLimit)
	e.writeOverLimit(context.Background(), keysFlushTimeout)
	assert.ElementsMatch(t, want, w.overLimit, "the rows of a failed insert come again; service.name has no limit")

	// On a later day the fields are out. They get a row for the day only
	// when they have more new values in it than their limit.
	nextDay := noon.Add(24 * time.Hour)
	e.now = func() time.Time { return nextDay }
	for i, n := range []string{"5", "6", "7"} {
		w.overLimit = nil
		e.WriteLogs(context.Background(), logsOf(t,
			map[string]any{"service.name": "svc-" + n, "k8s.pod.uid": "uid-" + n},
			map[string]any{"http.method": "GET", "user.id": "u" + n}))
		e.writeOverLimit(context.Background(), keysFlushTimeout)
		if i < 2 {
			assert.Empty(t, w.overLimit, "value %d of the day", i+1)
		}
	}
	for i := range want {
		want[i].day = utcDay(nextDay)
	}
	assert.ElementsMatch(t, want, w.overLimit, "the third value of the day is over the limit of 2")
}

func TestFieldWithARowIsOutFromTheFirstPush(t *testing.T) {
	testCases := []struct {
		name       string
		inDatabase []fieldKey
		failRead   bool
		wantRows   []string
		wantSets   []string
	}{
		{
			name: "RowsOfARecordFieldAndAResourceAttribute_BothOut",
			inDatabase: []fieldKey{
				{ctx: contextAttribute, dataType: typeString, name: "user.id"},
				{ctx: contextResource, dataType: typeString, name: "k8s.pod.uid"},
			},
			wantRows: []string{"k8s.pod.uid=uid-1 (not in the id)", "service.name=checkout"},
			wantSets: []string{"{http.method=GET, user.id=u1*}"},
		},
		{
			name:       "RowOfTheNameWithAnotherDataType_FieldStaysIn",
			inDatabase: []fieldKey{{ctx: contextAttribute, dataType: typeFloat64, name: "user.id"}},
			wantRows:   []string{"k8s.pod.uid=uid-1", "service.name=checkout"},
			wantSets:   []string{"{http.method=GET, user.id=u1}"},
		},
		{
			name:       "RowOfTheNameInAnotherContext_FieldStaysIn",
			inDatabase: []fieldKey{{ctx: contextScope, dataType: typeString, name: "user.id"}, {ctx: contextAttribute, dataType: typeString, name: "k8s.pod.uid"}},
			wantRows:   []string{"k8s.pod.uid=uid-1", "service.name=checkout"},
			wantSets:   []string{"{http.method=GET, user.id=u1}"},
		},
		{
			name:       "FailedRead_WriterCountsOnItsOwn",
			inDatabase: []fieldKey{{ctx: contextAttribute, dataType: typeString, name: "user.id"}},
			failRead:   true,
			wantRows:   []string{"k8s.pod.uid=uid-1", "service.name=checkout"},
			wantSets:   []string{"{http.method=GET, user.id=u1}"},
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			e, w := newTestWriter(t, Settings{Signal: pipeline.SignalLogs})
			noon := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
			e.now = func() time.Time { return noon }
			w.inDatabase, w.failRead = testCase.inDatabase, testCase.failRead
			e.readOverLimit(context.Background(), overLimitStartTimeout)
			assert.Equal(t, utcDay(noon)-6, w.since, "the read has the rows of a week")

			e.WriteLogs(context.Background(), logsOf(t,
				map[string]any{"service.name": "checkout", "k8s.pod.uid": "uid-1"},
				map[string]any{"http.method": "GET", "user.id": "u1"}))
			rows := w.rows
			lines, _ := w.takeRows()
			assert.Equal(t, testCase.wantRows, lines)
			w.rows = rows
			assert.Equal(t, testCase.wantSets, w.takeSets())
		})
	}
}

func TestFieldOfARunningWriterGoesOutAtARowAndStaysOutAfterIt(t *testing.T) {
	e, w := newTestWriter(t, Settings{Signal: pipeline.SignalLogs})
	noon := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	push := func(at time.Time, pod, user string) (rows, sets []string) {
		e.now = func() time.Time { return at }
		e.WriteLogs(context.Background(), logsOf(t,
			map[string]any{"service.name": "checkout", "k8s.pod.uid": pod},
			map[string]any{"http.method": "GET", "user.id": user}))
		written := w.rows
		rows, _ = w.takeRows()
		w.rows = written
		return rows, w.takeSets()
	}

	rows, sets := push(noon, "uid-1", "u1")
	assert.Equal(t, []string{"k8s.pod.uid=uid-1", "service.name=checkout"}, rows)
	assert.Equal(t, []string{"{http.method=GET, user.id=u1}"}, sets)

	// Another collector counted the two fields over their limit.
	w.inDatabase = []fieldKey{
		{ctx: contextAttribute, dataType: typeString, name: "user.id"},
		{ctx: contextResource, dataType: typeString, name: "k8s.pod.uid"},
	}
	e.readOverLimit(context.Background(), keysFlushTimeout)
	rows, sets = push(noon.Add(time.Minute), "uid-2", "u2")
	assert.Equal(t, []string{"k8s.pod.uid=uid-2 (not in the id)", "service.name=checkout"}, rows, "the resource has a new id, so its rows come again")
	assert.Equal(t, []string{"{http.method=GET, user.id=u2*}"}, sets)
	e.writeOverLimit(context.Background(), keysFlushTimeout)
	assert.Empty(t, w.overLimit, "a field that is out by the row of another collector gets no row here")

	// The rows are older than a week. The ids that were written ahead for
	// a day have the fields out, so a running writer keeps them out.
	w.inDatabase = nil
	e.readOverLimit(context.Background(), keysFlushTimeout)
	rows, sets = push(noon.Add(8*24*time.Hour), "uid-3", "u3")
	assert.Equal(t, []string{"k8s.pod.uid=uid-3 (not in the id)", "service.name=checkout"}, rows)
	assert.Equal(t, []string{"{http.method=GET, user.id=u3*}"}, sets)
}

// A row of the day says that the collectors have the limit of values of the
// field for the day. A collector that reads it writes no more sample of the
// field in the day: each collector, and each start of one, would add a
// sample for the same day.
func TestFieldWithARowOfTheDayWritesNoMoreSampleInTheDay(t *testing.T) {
	noon := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	testCases := []struct {
		name      string
		failStart bool
		// rowDayAtStart is the day of the row at the read of the start, and
		// rowDayLater at a later read. A rowDayLater of 0 is no later read.
		rowDayAtStart uint64
		valuesBetween int
		wantBetween   int
		rowDayLater   uint64
		wantSample    int
		wantNextDay   int
	}{
		{name: "RowOfTheDay_AtTheStart_NoSampleUntilTheNextDay", rowDayAtStart: utcDay(noon), wantSample: 0, wantNextDay: 3},
		{name: "RowOfTheDayBefore_AtTheStart_Sample", rowDayAtStart: utcDay(noon) - 1, wantSample: 3, wantNextDay: 3},
		{name: "RowOfTheDay_AfterAFailedReadOfTheStart_NoSample", failStart: true, rowDayLater: utcDay(noon), wantSample: 0, wantNextDay: 3},
		{name: "RowOfTheDay_OfAnotherCollector_EndsTheSampleOfARunningOne", rowDayAtStart: utcDay(noon) - 1, valuesBetween: 1, wantBetween: 1, rowDayLater: utcDay(noon), wantSample: 0, wantNextDay: 3},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			e, w := newTestWriter(t, Settings{Signal: pipeline.SignalLogs})
			e.records.limit = 2
			w.inDatabase = []fieldKey{{ctx: contextAttribute, dataType: typeString, name: "user.id"}}
			sample := func(at time.Time, prefix string, values int) int {
				e.now = func() time.Time { return at }
				var records []map[string]any
				for i := 1; i <= values; i++ {
					records = append(records, map[string]any{"http.method": "GET", "user.id": fmt.Sprintf("%s%d", prefix, i)})
				}
				e.WriteLogs(context.Background(), logsWith(t, map[string]any{"service.name": "checkout"}, records...))
				rows := 0
				for _, r := range w.rows {
					if r.key.name == "user.id" {
						assert.False(t, r.inHash, "the field is out of the hash from the first push")
						rows++
					}
				}
				w.rows = nil
				return rows
			}
			e.now = func() time.Time { return noon }
			w.failRead, w.inDatabaseDay = testCase.failStart, testCase.rowDayAtStart
			e.readOverLimit(context.Background(), overLimitStartTimeout)
			if testCase.rowDayLater != 0 {
				assert.Equal(t, testCase.wantBetween, sample(noon, "t", testCase.valuesBetween))
				w.failRead, w.inDatabaseDay = false, testCase.rowDayLater
				e.readOverLimit(context.Background(), keysFlushTimeout)
			}
			assert.Equal(t, testCase.wantSample, sample(noon, "u", 5))
			assert.Equal(t, testCase.wantNextDay, sample(noon.Add(24*time.Hour), "v", 5), "the sample of a new day has limit + 1 values")
		})
	}
}

// A field has the limit of its kind: the sample of a field over its limit
// has one value more than the limit.
func TestFieldHasTheLimitOfItsKind(t *testing.T) {
	testCases := []struct {
		name       string
		field      string
		record     func(i int) (attrs, body map[string]any)
		wantSample int
	}{
		{
			name:       "StringAttribute_Under1024_AllInTheSets",
			field:      "user.id",
			record:     func(i int) (attrs, body map[string]any) { return map[string]any{"user.id": fmt.Sprintf("u%d", i)}, nil },
			wantSample: 0,
		},
		{
			name:       "NumberAttribute_Over64",
			field:      "order.id",
			record:     func(i int) (attrs, body map[string]any) { return map[string]any{"order.id": int64(i)}, nil },
			wantSample: 65,
		},
		{
			name:  "StringBodyField_Over128",
			field: "user.id",
			record: func(i int) (attrs, body map[string]any) {
				return nil, map[string]any{"user": map[string]any{"id": fmt.Sprintf("u%d", i)}}
			},
			wantSample: 129,
		},
		{
			name:       "NumberBodyField_Over64",
			field:      "bytes",
			record:     func(i int) (attrs, body map[string]any) { return nil, map[string]any{"bytes": float64(i) + 0.5} },
			wantSample: 65,
		},
		{
			name:       "NumberArrayBodyField_Over64",
			field:      "sizes",
			record:     func(i int) (attrs, body map[string]any) { return nil, map[string]any{"sizes": []any{int64(i)}} },
			wantSample: 65,
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			e, w := newTestWriter(t, Settings{Signal: pipeline.SignalLogs, BodyJSON: &BodyJSONLimits{MaxDepthTraverse: 22, MaxArrayElementsAllowed: 100, MaxKeysAtLevel: 1024}})
			ld := plog.NewLogs()
			rl := ld.ResourceLogs().AppendEmpty()
			rl.Resource().Attributes().PutStr("service.name", "checkout")
			lrs := rl.ScopeLogs().AppendEmpty().LogRecords()
			for i := 1; i <= 300; i++ {
				attrs, body := testCase.record(i)
				lr := lrs.AppendEmpty()
				require.NoError(t, lr.Attributes().FromRaw(attrs))
				if body != nil {
					require.NoError(t, lr.Body().SetEmptyMap().FromRaw(body))
				}
			}
			e.WriteLogs(context.Background(), ld)
			inSets, sample := 0, 0
			for _, r := range w.rows {
				switch {
				case r.key.name != testCase.field:
				case r.inHash:
					inSets++
				default:
					sample++
				}
			}
			assert.Equal(t, testCase.wantSample, sample)
			if testCase.wantSample == 0 {
				assert.Equal(t, 300, inSets)
			} else {
				assert.InDelta(t, testCase.wantSample-1, inSets, 20, "the count is an estimate")
			}
		})
	}
}
