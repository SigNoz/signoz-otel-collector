package changes

import (
	"context"
	"errors"
	"sort"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pipeline"
	"go.uber.org/zap"
)

type fakeRowWriter struct {
	err     error
	writes  [][]Row
	capped  []cappedService
	readErr error
}

func (f *fakeRowWriter) readCappedServices(_ context.Context, _ string, _ uint64, _ int) ([]cappedService, error) {
	return f.capped, f.readErr
}

func (f *fakeRowWriter) writeRows(_ context.Context, rows []Row) error {
	if f.err != nil {
		return f.err
	}
	f.writes = append(f.writes, rows)
	return nil
}

func newTestWriter(t *testing.T, signal pipeline.Signal, now *time.Time) (*Writer, *fakeRowWriter) {
	t.Helper()
	return newTestWriterWithConfig(t, DefaultConfig(), signal, now)
}

func newTestWriterWithConfig(t *testing.T, cfg Config, signal pipeline.Signal, now *time.Time) (*Writer, *fakeRowWriter) {
	t.Helper()
	rows := &fakeRowWriter{}
	writer, err := newWriter(cfg, Settings{
		Signal:     signal,
		Logger:     zap.NewNop(),
		Telemetry:  componenttest.NewNopTelemetrySettings(),
		ExporterID: "test",
	}, rows)
	require.NoError(t, err)
	writer.now = func() time.Time { return *now }
	t.Cleanup(writer.Shutdown)
	return writer, rows
}

func newTestMap(t *testing.T, raw map[string]any) pcommon.Map {
	t.Helper()
	m := pcommon.NewMap()
	require.NoError(t, m.FromRaw(raw))
	return m
}

type detectedSighting struct {
	resource map[string]any
	offset   time.Duration
	traceID  string
}

func TestWriterWriteDetected(t *testing.T) {
	type push struct {
		after     time.Duration
		insertErr error
		sightings []detectedSighting
		// expected is the version and trace id of each row of the insert, sorted.
		expected [][2]string
	}
	testCases := []struct {
		name   string
		pushes []push
	}{
		{
			name: "FirstSighting_Written_SecondPushSkipped",
			pushes: []push{
				{sightings: []detectedSighting{{resource: map[string]any{"service.name": "checkout", "service.version": "1.4.2"}, traceID: "a1"}}, expected: [][2]string{{"1.4.2", "a1"}}},
				{after: time.Minute, sightings: []detectedSighting{{resource: map[string]any{"service.name": "checkout", "service.version": "1.4.2"}, traceID: "a2"}}},
			},
		},
		{
			name: "SameKeyTwiceInBatch_EarliestSightingKept",
			pushes: []push{
				{
					sightings: []detectedSighting{
						{resource: map[string]any{"service.name": "cart", "service.version": "v9", "k8s.pod.name": "cart-1"}, offset: -2 * time.Second, traceID: "b-late"},
						{resource: map[string]any{"service.name": "cart", "service.version": "v9", "k8s.pod.name": "cart-2"}, offset: -8 * time.Second, traceID: "b-early"},
						{resource: map[string]any{"service.name": "cart", "service.version": "v9", "k8s.pod.name": "cart-3"}, offset: -5 * time.Second, traceID: "b-middle"},
					},
					expected: [][2]string{{"v9", "b-early"}},
				},
			},
		},
		{
			name: "NewVersionAndNewLabel_EachWritten",
			pushes: []push{
				{sightings: []detectedSighting{{resource: map[string]any{"service.name": "ledger", "service.version": "7", "k8s.namespace.name": "fin"}, traceID: "c1"}}, expected: [][2]string{{"7", "c1"}}},
				{
					after: time.Minute,
					sightings: []detectedSighting{
						{resource: map[string]any{"service.name": "ledger", "service.version": "8", "k8s.namespace.name": "fin"}, traceID: "c2"},
						{resource: map[string]any{"service.name": "ledger", "service.version": "7", "k8s.namespace.name": "fin-canary"}, traceID: "c3"},
						{resource: map[string]any{"service.name": "ledger", "service.version": "7", "k8s.namespace.name": "fin"}, traceID: "c4"},
					},
					expected: [][2]string{{"7", "c3"}, {"8", "c2"}},
				},
			},
		},
		{
			name: "NextWindow_WrittenAgain",
			pushes: []push{
				{sightings: []detectedSighting{{resource: map[string]any{"service.name": "search", "service.version": "11.0"}, traceID: "d1"}}, expected: [][2]string{{"11.0", "d1"}}},
				{after: 31 * time.Minute, sightings: []detectedSighting{{resource: map[string]any{"service.name": "search", "service.version": "11.0"}, traceID: "d2"}}, expected: [][2]string{{"11.0", "d2"}}},
			},
		},
		{
			name: "LateTelemetry_SkippedInsideWindow",
			pushes: []push{
				{sightings: []detectedSighting{{resource: map[string]any{"service.name": "mailer", "service.version": "3.3"}, offset: -3 * time.Hour, traceID: "e1"}}, expected: [][2]string{{"3.3", "e1"}}},
				{after: time.Minute, sightings: []detectedSighting{{resource: map[string]any{"service.name": "mailer", "service.version": "3.3"}, offset: -3 * time.Hour, traceID: "e2"}}},
			},
		},
		{
			name: "FailedInsert_WrittenAtNextPush",
			pushes: []push{
				{insertErr: errors.New("table does not exist"), sightings: []detectedSighting{{resource: map[string]any{"service.name": "auth", "service.version": "5.1"}, traceID: "f1"}}},
				{after: time.Minute, sightings: []detectedSighting{{resource: map[string]any{"service.name": "auth", "service.version": "5.1"}, traceID: "f2"}}, expected: [][2]string{{"5.1", "f2"}}},
			},
		},
		{
			name: "NoVersion_NothingWritten",
			pushes: []push{
				{sightings: []detectedSighting{{resource: map[string]any{"service.name": "frontend"}, traceID: "g1"}}},
			},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			now := time.Date(2026, 12, 24, 10, 5, 0, 0, time.UTC)
			writer, rows := newTestWriter(t, pipeline.SignalTraces, &now)

			for _, push := range testCase.pushes {
				now = now.Add(push.after)
				rows.err, rows.writes = push.insertErr, nil

				batch := writer.NewBatch()
				for _, sighting := range push.sightings {
					batch.AddDetected(context.Background(), newTestMap(t, sighting.resource), uint64(now.Add(sighting.offset).UnixMilli()), Evidence{TraceID: sighting.traceID})
				}
				writer.Write(context.Background(), batch)

				var written [][2]string
				for _, write := range rows.writes {
					for _, row := range write {
						assert.Equal(t, "detected", row.Source)
						assert.Equal(t, "traces", row.Signal)
						written = append(written, [2]string{row.Labels.Values.ToMap()["service.version"], row.MetadataAttributes["trace_id"]})
					}
				}
				sort.Slice(written, func(i, j int) bool { return written[i][0] < written[j][0] })
				assert.Equal(t, push.expected, written)
			}
		})
	}
}

func TestWriterWriteDetectedKeepsTelemetryTime(t *testing.T) {
	testCases := []struct {
		name   string
		offset time.Duration
	}{
		{name: "ThreeDaysBack_NotClamped", offset: -72 * time.Hour},
		{name: "OneHourAhead_NotClamped", offset: time.Hour},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			now := time.Date(2026, 12, 24, 10, 5, 0, 0, time.UTC)
			writer, rows := newTestWriter(t, pipeline.SignalLogs, &now)
			unixMilli := uint64(now.Add(testCase.offset).UnixMilli())

			batch := writer.NewBatch()
			batch.AddDetected(context.Background(), newTestMap(t, map[string]any{"service.name": "billing", "service.version": "2.2.0"}), unixMilli, Evidence{LogID: "2zG0aB3cD4eF5gH6iJ7kL8mN9oP"})
			writer.Write(context.Background(), batch)

			require.Len(t, rows.writes, 1)
			require.Len(t, rows.writes[0], 1)
			assert.Equal(t, unixMilli, rows.writes[0][0].UnixMilli)
		})
	}
}

func TestWriterWritePushed(t *testing.T) {
	now := time.Date(2026, 12, 24, 10, 5, 0, 0, time.UTC)
	testCases := []struct {
		name              string
		resource          map[string]any
		offset            time.Duration
		expectedAdded     bool
		expectedUnixMilli uint64
	}{
		{
			name:              "InsideBounds_TimeKept",
			resource:          map[string]any{"service.name": "checkout", "service.version": "1.42.0", "deployment.environment.name": "production"},
			offset:            -20 * time.Minute,
			expectedAdded:     true,
			expectedUnixMilli: uint64(now.Add(-20 * time.Minute).UnixMilli()),
		},
		{
			name:              "MoreThanOneDayBack_ClampedToNow",
			resource:          map[string]any{"service.name": "cart", "service.version": "v10"},
			offset:            -25 * time.Hour,
			expectedAdded:     true,
			expectedUnixMilli: uint64(now.UnixMilli()),
		},
		{
			name:              "MoreThanTenMinutesAhead_ClampedToNow",
			resource:          map[string]any{"service.name": "ledger", "service.version": "9"},
			offset:            11 * time.Minute,
			expectedAdded:     true,
			expectedUnixMilli: uint64(now.UnixMilli()),
		},
		{
			name:              "NineMinutesAhead_TimeKept",
			resource:          map[string]any{"service.name": "search", "service.version": "11.1"},
			offset:            9 * time.Minute,
			expectedAdded:     true,
			expectedUnixMilli: uint64(now.Add(9 * time.Minute).UnixMilli()),
		},
		{
			name:     "NoVersionOnResource_Skipped",
			resource: map[string]any{"service.name": "mailer"},
		},
		{
			name:     "NoServiceNameOnResource_Skipped",
			resource: map[string]any{"service.version": "3.4"},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			clock := now
			writer, rows := newTestWriter(t, pipeline.SignalLogs, &clock)
			recordAttributes := newTestMap(t, map[string]any{"deployment.status": "succeeded"})

			batch := writer.NewBatch()
			added := batch.AddPushed(context.Background(), newTestMap(t, testCase.resource), "signoz.deployment", "2zG1qR2sT3uV4wX5yZ6aB7cD8eF", uint64(now.Add(testCase.offset).UnixMilli()), recordAttributes)
			writer.Write(context.Background(), batch)

			assert.Equal(t, testCase.expectedAdded, added)
			if !testCase.expectedAdded {
				assert.Empty(t, rows.writes)
				return
			}
			require.Len(t, rows.writes, 1)
			require.Len(t, rows.writes[0], 1)
			assert.Equal(t, "pushed", rows.writes[0][0].Source)
			assert.Equal(t, testCase.expectedUnixMilli, rows.writes[0][0].UnixMilli)
		})
	}
}

func TestWriterWritePushedNeverDeduplicated(t *testing.T) {
	testCases := []struct {
		name   string
		logIDs []string
	}{
		{name: "SameDeploymentTwiceInBatch_BothWritten", logIDs: []string{"2zG2gH3iJ4kL5mN6oP7qR8sT9uV", "2zG2wX4yZ5aB6cD7eF8gH9iJ0kL"}},
		{name: "SameDeploymentThreeTimes_AllWritten", logIDs: []string{"2zG3mN5oP6qR7sT8uV9wX0yZ1aB", "2zG3cD2eF3gH4iJ5kL6mN7oP8qR", "2zG3sT9uV0wX1yZ2aB3cD4eF5gH"}},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			now := time.Date(2026, 12, 24, 10, 5, 0, 0, time.UTC)
			writer, rows := newTestWriter(t, pipeline.SignalLogs, &now)
			resource := newTestMap(t, map[string]any{"service.name": "payments", "service.version": "6.0.3"})

			var eventIDs []string
			for _, logID := range testCase.logIDs {
				batch := writer.NewBatch()
				require.True(t, batch.AddPushed(context.Background(), resource, "signoz.deployment", logID, uint64(now.UnixMilli()), pcommon.NewMap()))
				writer.Write(context.Background(), batch)
			}
			for _, write := range rows.writes {
				for _, row := range write {
					eventIDs = append(eventIDs, row.EventID)
				}
			}
			assert.Equal(t, testCase.logIDs, eventIDs)
		})
	}
}

func TestConfigValidate(t *testing.T) {
	testCases := []struct {
		name     string
		config   Config
		errorMsg string
	}{
		{name: "Default_Valid", config: DefaultConfig()},
		{name: "ZeroMaxPast_Invalid", config: Config{MaxFuture: 5 * time.Minute}, errorMsg: "changes::max_past must be positive"},
		{name: "NegativeMaxFuture_Invalid", config: Config{MaxPast: 12 * time.Hour, MaxFuture: -time.Second}, errorMsg: "changes::max_future must be positive"},
		{name: "ZeroMaxVersionsPerDay_Invalid", config: Config{MaxPast: 6 * time.Hour, MaxFuture: time.Minute}, errorMsg: "changes::max_versions_per_day must be positive"},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			err := testCase.config.Validate()
			if testCase.errorMsg == "" {
				require.NoError(t, err)
				return
			}
			require.EqualError(t, err, testCase.errorMsg)
		})
	}
}
