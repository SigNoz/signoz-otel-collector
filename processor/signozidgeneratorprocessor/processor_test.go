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

	"github.com/SigNoz/signoz-otel-collector/constants"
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

	sameTimeID, err := ksuid.NewRandomWithTime(ts)
	require.NoError(t, err)

	testCases := []struct {
		name         string
		ts           time.Time
		ots          time.Time
		existing     any
		expectedTime time.Time
	}{
		{name: "Timestamp", ts: ts, ots: ots, expectedTime: ts},
		{name: "TimestampZero_FallsBackToObserved", ots: ots, expectedTime: ots},
		{name: "ExistingID_Replaced", ts: ts, existing: sameTimeID.String(), expectedTime: ts},
		{name: "ExistingEmptyID_Replaced", ts: ts, existing: "", expectedTime: ts},
		{name: "ExistingNonStringID_Replaced", ts: ts, existing: int64(7), expectedTime: ts},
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
				require.NoError(t, lr.Attributes().PutEmpty(constants.LogIDAttributeKey).FromRaw(testCase.existing))
			}

			_, err := processLogs(context.Background(), ld)
			require.NoError(t, err)

			assert.Equal(t, testCase.expectedTime, parseIDTime(t, lr.Attributes(), constants.LogIDAttributeKey).UTC())

			v, _ := lr.Attributes().Get(constants.LogIDAttributeKey)
			assert.NotEqual(t, testCase.existing, v.Str())
		})
	}
}

func TestProcessLogsNoTimestamps_UsesNow(t *testing.T) {
	ld := plog.NewLogs()
	lr := ld.ResourceLogs().AppendEmpty().ScopeLogs().AppendEmpty().LogRecords().AppendEmpty()
	before := time.Now().Truncate(time.Second)

	_, err := processLogs(context.Background(), ld)
	require.NoError(t, err)

	assert.False(t, parseIDTime(t, lr.Attributes(), constants.LogIDAttributeKey).Before(before))
}

func TestProcessLogsUniqueIDs(t *testing.T) {
	ld := plog.NewLogs()
	lrs := ld.ResourceLogs().AppendEmpty().ScopeLogs().AppendEmpty().LogRecords()
	ts := pcommon.NewTimestampFromTime(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	for range 100 {
		lrs.AppendEmpty().SetTimestamp(ts)
	}

	_, err := processLogs(context.Background(), ld)
	require.NoError(t, err)

	seen := map[string]struct{}{}
	for i := 0; i < lrs.Len(); i++ {
		v, ok := lrs.At(i).Attributes().Get(constants.LogIDAttributeKey)
		require.True(t, ok)
		seen[v.Str()] = struct{}{}
	}
	assert.Len(t, seen, lrs.Len())
}
