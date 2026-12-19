package signozlogspatternprocessor

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/consumer/consumertest"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.opentelemetry.io/otel/sdk/metric/metricdata/metricdatatest"

	"github.com/SigNoz/signoz-otel-collector/constants"
	lp "github.com/SigNoz/signoz-otel-collector/pkg/logspattern"
	"github.com/SigNoz/signoz-otel-collector/processor/signozlogspatternprocessor/internal/metadatatest"
	"github.com/SigNoz/signoz-otel-collector/utils/fingerprint"
)

type line struct {
	logID string
	text  string
}

// batch puts each line under its own resource, service.name = its log ID.
func batch(lines ...line) plog.Logs {
	ld := plog.NewLogs()
	for _, l := range lines {
		rl := ld.ResourceLogs().AppendEmpty()
		rl.Resource().Attributes().PutStr("service.name", "svc-"+l.logID)
		lr := rl.ScopeLogs().AppendEmpty().LogRecords().AppendEmpty()
		lr.Body().SetStr(l.text)
		if l.logID != "" {
			lr.Attributes().PutStr(constants.LogIDAttributeKey, l.logID)
		}
	}
	return ld
}

func fingerprintOf(logID string) string {
	return fingerprint.CalculateFingerprint(map[string]any{"service.name": "svc-" + logID}, fingerprint.ResourceHierarchy())
}

func rowsOf(t *testing.T, sink *consumertest.LogsSink, kind string) []plog.LogRecord {
	var out []plog.LogRecord
	for _, ld := range sink.AllLogs() {
		require.Equal(t, 1, ld.ResourceLogs().Len())
		require.Equal(t, 1, ld.ResourceLogs().At(0).ScopeLogs().Len())
		lrs := ld.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords()
		for i := 0; i < lrs.Len(); i++ {
			if lp.Str(lrs.At(i), lp.AttrKind) == kind {
				out = append(out, lrs.At(i))
			}
		}
	}
	return out
}

func TestConsumeLogs(t *testing.T) {
	testCases := []struct {
		name          string
		batches       []plog.Logs
		wantMappings  map[string]string
		wantWidenings int
		wantLines     int64
		wantNew       int64
		wantWidened   int64
		wantPatterns  int64
	}{
		{
			name:         "NewPattern_MappingAndChange",
			batches:      []plog.Logs{batch(line{logID: "a1", text: "disk sda full"})},
			wantMappings: map[string]string{"a1": "disk sda full"},
			wantLines:    1,
			wantNew:      1,
			wantPatterns: 1,
		},
		{
			name: "Widening_LaterLogGetsWiderPattern_ChangeFromOldID",
			batches: []plog.Logs{
				batch(line{logID: "b1", text: "user 42 logged in"}),
				batch(line{logID: "b2", text: "user 7 logged in"}),
			},
			wantMappings:  map[string]string{"b1": "user 42 logged in", "b2": "user <*> logged in"},
			wantWidenings: 1,
			wantLines:     2,
			wantNew:       1,
			wantWidened:   1,
			wantPatterns:  1,
		},
		{
			name:         "NoLogID_NoMapping",
			batches:      []plog.Logs{batch(line{text: "cache warmup done"}, line{logID: "c2", text: "cache warmup done"})},
			wantMappings: map[string]string{"c2": "cache warmup done"},
			wantLines:    2,
			wantNew:      1,
			wantPatterns: 1,
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			sink := &consumertest.LogsSink{}
			tt := componenttest.NewTelemetry()
			t.Cleanup(func() { require.NoError(t, tt.Shutdown(context.Background())) })
			p, err := newProcessor(createDefaultConfig(), metadatatest.NewSettings(tt).TelemetrySettings, sink)
			require.NoError(t, err)
			for _, b := range testCase.batches {
				require.NoError(t, p.ConsumeLogs(context.Background(), b))
			}
			templates := map[uint64]string{}
			widenings := 0
			for _, lr := range rowsOf(t, sink, lp.KindChange) {
				templates[lp.Uint(lr, lp.AttrPatternID)] = lr.Body().Str()
				if lp.Uint(lr, lp.AttrFromID) != 0 {
					widenings++
				}
			}
			got := map[string]string{}
			for _, lr := range rowsOf(t, sink, lp.KindMapping) {
				got[lp.Str(lr, lp.AttrLogID)] = templates[lp.Uint(lr, lp.AttrPatternID)]
				assert.Equal(t, fingerprintOf(lp.Str(lr, lp.AttrLogID)), lp.Str(lr, lp.AttrFingerprint))
			}
			assert.Equal(t, testCase.wantMappings, got)
			assert.Equal(t, testCase.wantWidenings, widenings)
			metadatatest.AssertEqualSignozlogspatternprocessorLines(t, tt, []metricdata.DataPoint[int64]{{Value: testCase.wantLines}}, metricdatatest.IgnoreTimestamp())
			metadatatest.AssertEqualSignozlogspatternprocessorPatternChanges(t, tt, []metricdata.DataPoint[int64]{
				{Attributes: attribute.NewSet(attribute.String("kind", "new")), Value: testCase.wantNew},
				{Attributes: attribute.NewSet(attribute.String("kind", "widened")), Value: testCase.wantWidened},
			}, metricdatatest.IgnoreTimestamp())
			metadatatest.AssertEqualSignozlogspatternprocessorPatternCount(t, tt, []metricdata.DataPoint[int64]{{Value: testCase.wantPatterns}}, metricdatatest.IgnoreTimestamp())
		})
	}
}

func TestConsumeLogs_RowsCarryInstanceID(t *testing.T) {
	testCases := []struct {
		name     string
		instance string
	}{
		{name: "ServiceInstanceIDSet_ThatID", instance: "collector-7"},
		{name: "NoServiceInstanceID_RandomID"},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			settings := componenttest.NewNopTelemetrySettings()
			if testCase.instance != "" {
				settings.Resource.Attributes().PutStr("service.instance.id", testCase.instance)
			}
			sink := &consumertest.LogsSink{}
			p, err := newProcessor(createDefaultConfig(), settings, sink)
			require.NoError(t, err)

			require.NoError(t, p.ConsumeLogs(context.Background(), batch(line{logID: "e1", text: "job 9 queued"})))

			changes := rowsOf(t, sink, lp.KindChange)
			mappings := rowsOf(t, sink, lp.KindMapping)
			require.Len(t, changes, 1)
			require.Len(t, mappings, 1)
			got := lp.Str(changes[0], lp.AttrInstanceID)
			assert.NotEmpty(t, got)
			if testCase.instance != "" {
				assert.Equal(t, testCase.instance, got)
			}
			assert.Equal(t, got, lp.Str(mappings[0], lp.AttrInstanceID))
			assert.NotZero(t, changes[0].Timestamp())
		})
	}
}

// fakeStore loads state and err; saves go to saved. block makes the first
// save wait until its context ends.
type fakeStore struct {
	state []byte
	err   error
	block bool

	mu      sync.Mutex
	saved   [][]byte
	ids     []string
	blocked chan struct{}
}

func (s *fakeStore) Start(context.Context, component.Host) error { return nil }
func (s *fakeStore) Shutdown(context.Context) error              { return nil }
func (s *fakeStore) LatestState(context.Context) ([]byte, error) { return s.state, s.err }

func (s *fakeStore) SaveState(ctx context.Context, instanceID string, state []byte) error {
	s.mu.Lock()
	first := len(s.saved) == 0 && s.blocked == nil
	if first && s.block {
		s.blocked = make(chan struct{})
		close(s.blocked)
		s.mu.Unlock()
		<-ctx.Done()
		return ctx.Err()
	}
	s.saved = append(s.saved, state)
	s.ids = append(s.ids, instanceID)
	s.mu.Unlock()
	return nil
}

func (s *fakeStore) saves() ([][]byte, []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([][]byte(nil), s.saved...), append([]string(nil), s.ids...)
}

type notStateStore struct {
	component.StartFunc
	component.ShutdownFunc
}

type hostWith map[component.ID]component.Component

func (h hostWith) GetExtensions() map[component.ID]component.Component { return h }

func TestStart_State(t *testing.T) {
	learned, err := newProcessor(createDefaultConfig(), componenttest.NewNopTelemetrySettings(), &consumertest.LogsSink{})
	require.NoError(t, err)
	require.NoError(t, learned.ConsumeLogs(context.Background(), batch(line{logID: "f1", text: "queue 3 drained"}, line{logID: "f2", text: "queue 8 drained"})))
	state, err := learned.miner.State()
	require.NoError(t, err)

	id := component.MustNewID("signozlogspatternstate")
	testCases := []struct {
		name        string
		host        hostWith
		wantErr     bool
		wantLearned bool
	}{
		{name: "StateFound_TreeLoaded", host: hostWith{id: &fakeStore{state: state}}, wantLearned: true},
		{name: "NoState_StartsEmpty", host: hostWith{id: &fakeStore{}}},
		{name: "ReadFails_StartsEmpty", host: hostWith{id: &fakeStore{err: errors.New("clickhouse down")}}},
		{name: "StateInvalid_StartsEmpty", host: hostWith{id: &fakeStore{state: []byte("{")}}},
		{name: "ExtensionMissing_Error", host: hostWith{}, wantErr: true},
		{name: "ExtensionWrongKind_Error", host: hostWith{id: notStateStore{}}, wantErr: true},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			cfg := createDefaultConfig()
			cfg.State = &id
			cfg.SnapshotInterval = 0
			sink := &consumertest.LogsSink{}
			p, err := newProcessor(cfg, componenttest.NewNopTelemetrySettings(), sink)
			require.NoError(t, err)
			err = p.Start(context.Background(), testCase.host)
			if testCase.wantErr {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, p.Shutdown(context.Background())) })

			require.NoError(t, p.ConsumeLogs(context.Background(), batch(line{logID: "f3", text: "queue 5 drained"})))

			assert.Equal(t, testCase.wantLearned, len(rowsOf(t, sink, lp.KindChange)) == 0)
		})
	}
}

func TestSaveState_EveryIntervalAndAtShutdown(t *testing.T) {
	id := component.MustNewID("signozlogspatternstate")
	store := &fakeStore{}
	cfg := createDefaultConfig()
	cfg.State = &id
	cfg.SnapshotInterval = 10 * time.Millisecond
	settings := componenttest.NewNopTelemetrySettings()
	settings.Resource.Attributes().PutStr("service.instance.id", "collector-3")
	p, err := newProcessor(cfg, settings, &consumertest.LogsSink{})
	require.NoError(t, err)
	require.NoError(t, p.Start(context.Background(), hostWith{id: store}))
	require.Eventually(t, func() bool { saved, _ := store.saves(); return len(saved) > 0 }, 5*time.Second, 5*time.Millisecond)
	require.NoError(t, p.ConsumeLogs(context.Background(), batch(line{logID: "g1", text: "shard 2 rebalanced"})))

	require.NoError(t, p.Shutdown(context.Background()))

	saved, ids := store.saves()
	require.GreaterOrEqual(t, len(saved), 2)
	assert.Equal(t, "collector-3", ids[len(ids)-1])
	restored, err := newProcessor(createDefaultConfig(), componenttest.NewNopTelemetrySettings(), &consumertest.LogsSink{})
	require.NoError(t, err)
	require.NoError(t, restored.miner.LoadState(saved[len(saved)-1]))
	assert.Len(t, restored.miner.Patterns(), 1)
}

func TestShutdown_CancelsSaveInFlight(t *testing.T) {
	id := component.MustNewID("signozlogspatternstate")
	store := &fakeStore{block: true}
	cfg := createDefaultConfig()
	cfg.State = &id
	cfg.SnapshotInterval = 10 * time.Millisecond
	p, err := newProcessor(cfg, componenttest.NewNopTelemetrySettings(), &consumertest.LogsSink{})
	require.NoError(t, err)
	require.NoError(t, p.Start(context.Background(), hostWith{id: store}))
	require.Eventually(t, func() bool {
		store.mu.Lock()
		defer store.mu.Unlock()
		return store.blocked != nil
	}, 5*time.Second, 5*time.Millisecond)

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	assert.NoError(t, p.Shutdown(shutdownCtx))
	saved, _ := store.saves()
	assert.Len(t, saved, 1, "final save at shutdown")
}
