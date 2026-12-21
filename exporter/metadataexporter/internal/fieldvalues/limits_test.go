package fieldvalues

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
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
