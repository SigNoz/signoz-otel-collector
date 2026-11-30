package signozidgeneratorprocessor

import (
	"context"
	"testing"
	"time"

	"github.com/segmentio/ksuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
)

func parseIDTime(t *testing.T, attrs pcommon.Map, key string) time.Time {
	t.Helper()
	v, ok := attrs.Get(key)
	require.True(t, ok)
	id, err := ksuid.Parse(v.Str())
	require.NoError(t, err)
	return id.Time()
}

func TestProcessLogs(t *testing.T) {
	ts := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	ots := time.Date(2026, 3, 4, 9, 0, 0, 0, time.UTC)

	testCases := []struct {
		name         string
		timestamp    Timestamp
		ts           time.Time
		ots          time.Time
		existing     any
		expectedTime time.Time
		expectedID   string
	}{
		{name: "Timestamp", timestamp: TimestampTimestamp, ts: ts, ots: ots, expectedTime: ts},
		{name: "TimestampZero_FallsBackToObserved", timestamp: TimestampTimestamp, ots: ots, expectedTime: ots},
		{name: "ObservedTimestamp", timestamp: TimestampObservedTimestamp, ts: ts, ots: ots, expectedTime: ots},
		{name: "ObservedTimestampZero_FallsBackToTimestamp", timestamp: TimestampObservedTimestamp, ts: ts, expectedTime: ts},
		{name: "ExistingID_Kept", timestamp: TimestampTimestamp, ts: ts, existing: "2hQnVYqTH8n0ixBGRIr8MGbGTDf", expectedID: "2hQnVYqTH8n0ixBGRIr8MGbGTDf"},
		{name: "ExistingEmptyID_Replaced", timestamp: TimestampTimestamp, ts: ts, existing: "", expectedTime: ts},
		{name: "ExistingNonStringID_Replaced", timestamp: TimestampTimestamp, ts: ts, existing: int64(7), expectedTime: ts},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			ld := plog.NewLogs()
			lr := ld.ResourceLogs().AppendEmpty().ScopeLogs().AppendEmpty().LogRecords().AppendEmpty()
			if !testCase.ts.IsZero() {
				lr.SetTimestamp(pcommon.NewTimestampFromTime(testCase.ts))
			}
			if !testCase.ots.IsZero() {
				lr.SetObservedTimestamp(pcommon.NewTimestampFromTime(testCase.ots))
			}
			if testCase.existing != nil {
				require.NoError(t, lr.Attributes().PutEmpty("log.uid").FromRaw(testCase.existing))
			}

			p := newLogsProcessor(LogsConfig{Timestamp: testCase.timestamp, Attribute: "log.uid"})
			_, err := p.processLogs(context.Background(), ld)
			require.NoError(t, err)

			if testCase.expectedID != "" {
				v, _ := lr.Attributes().Get("log.uid")
				assert.Equal(t, testCase.expectedID, v.Str())
				return
			}
			assert.Equal(t, testCase.expectedTime, parseIDTime(t, lr.Attributes(), "log.uid").UTC())
		})
	}
}

func TestProcessLogsNoTimestamps_UsesNow(t *testing.T) {
	ld := plog.NewLogs()
	lr := ld.ResourceLogs().AppendEmpty().ScopeLogs().AppendEmpty().LogRecords().AppendEmpty()
	before := time.Now().Truncate(time.Second)

	_, err := newLogsProcessor(LogsConfig{Timestamp: TimestampTimestamp, Attribute: "id"}).processLogs(context.Background(), ld)
	require.NoError(t, err)

	assert.False(t, parseIDTime(t, lr.Attributes(), "id").Before(before))
}

func TestProcessLogsUniqueIDs(t *testing.T) {
	ld := plog.NewLogs()
	lrs := ld.ResourceLogs().AppendEmpty().ScopeLogs().AppendEmpty().LogRecords()
	ts := pcommon.NewTimestampFromTime(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	for range 100 {
		lrs.AppendEmpty().SetTimestamp(ts)
	}

	_, err := newLogsProcessor(LogsConfig{Timestamp: TimestampTimestamp, Attribute: "id"}).processLogs(context.Background(), ld)
	require.NoError(t, err)

	seen := map[string]struct{}{}
	for i := 0; i < lrs.Len(); i++ {
		v, ok := lrs.At(i).Attributes().Get("id")
		require.True(t, ok)
		seen[v.Str()] = struct{}{}
	}
	assert.Len(t, seen, lrs.Len())
}
