package signozlogspatternreceiver

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/consumer/consumertest"
	"go.uber.org/zap"

	lp "github.com/SigNoz/signoz-otel-collector/pkg/logspattern"
)

type fakeStore struct {
	nowAt    time.Time
	snapshot *struct {
		window uint64
		state  string
	}
	recs []queued
}

func (s *fakeStore) now(context.Context) (time.Time, error) { return s.nowAt, nil }

func (s *fakeStore) latestSnapshot(_ context.Context, upTo uint64) (uint64, string, bool, error) {
	if s.snapshot == nil || s.snapshot.window > upTo {
		return 0, "", false, nil
	}
	return s.snapshot.window, s.snapshot.state, true, nil
}

func (s *fakeStore) firstWindow(context.Context) (uint64, bool, error) {
	if len(s.recs) == 0 {
		return 0, false, nil
	}
	return s.recs[0].window, true, nil
}

func (s *fakeStore) records(_ context.Context, from, to uint64) ([]queued, error) {
	var out []queued
	for _, r := range s.recs {
		if r.window >= from && r.window <= to {
			out = append(out, r)
		}
	}
	return out, nil
}

func (s *fakeStore) instanceLines(_ context.Context, instance string, from, to uint64) ([]queued, error) {
	var out []queued
	for _, r := range s.recs {
		if r.kind == lp.KindLine && r.instance == instance && r.window >= from && r.window <= to {
			out = append(out, r)
		}
	}
	return out, nil
}

func (s *fakeStore) close() error { return nil }

func kinds(sink *consumertest.LogsSink) []string {
	var out []string
	for _, ld := range sink.AllLogs() {
		lrs := ld.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords()
		for i := 0; i < lrs.Len(); i++ {
			out = append(out, lp.Str(lrs.At(i), lp.AttrKind))
		}
	}
	return out
}

func TestStep(t *testing.T) {
	testCases := []struct {
		name      string
		snapshot  uint64
		recs      []queued
		wantKinds []string
	}{
		{
			name:      "NoSnapshot_StartsAtOldestRecord",
			recs:      []queued{{window: 100, kind: lp.KindLine, line: "a", instance: "y"}, {window: 101, kind: lp.KindLine, line: "b", instance: "y"}},
			wantKinds: []string{lp.KindStart, lp.KindLine, lp.KindWindowEnd, lp.KindLine, lp.KindWindowEnd},
		},
		{
			name: "Departure_LeaverLinesFromItsWindow_SentAsHandoff",
			recs: []queued{
				{window: 99, kind: lp.KindLine, line: "a", instance: "x"},
				{window: 100, kind: lp.KindLine, line: "b", instance: "x"},
				{window: 101, kind: lp.KindDeparture, instance: "x", ts: time.Unix(1000, 0)},
				{window: 101, kind: lp.KindLine, line: "c", instance: "x"},
			},
			wantKinds: []string{lp.KindStart, lp.KindLine, lp.KindWindowEnd, lp.KindLine, lp.KindWindowEnd, lp.KindLine, lp.KindHandoff, lp.KindHandoff, lp.KindWindowEnd},
		},
		{
			name:      "Snapshot_SkipsRecordsBeforeIt_SendsEmptyWindows",
			snapshot:  100,
			recs:      []queued{{window: 100, kind: lp.KindLine, line: "a"}},
			wantKinds: []string{lp.KindStart, lp.KindWindowEnd},
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			// Server time 1050 s with 30 s grace: window 101 is the last closed.
			st := &fakeStore{nowAt: time.Unix(1050, 0), recs: testCase.recs}
			if testCase.snapshot > 0 {
				st.snapshot = &struct {
					window uint64
					state  string
				}{window: testCase.snapshot, state: "{}"}
			}
			sink := &consumertest.LogsSink{}
			r := newReceiver(createDefaultConfig(), zap.NewNop(), sink, st)
			require.NoError(t, r.step(context.Background()))
			assert.Equal(t, testCase.wantKinds, kinds(sink))
			assert.Equal(t, uint64(101), r.cursor)
		})
	}
}
