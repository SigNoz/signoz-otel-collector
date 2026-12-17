package signozlogspatternexporter

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.uber.org/zap"

	lp "github.com/SigNoz/signoz-otel-collector/pkg/logspattern"
)

type fakeStore struct {
	mu         sync.Mutex
	failNext   bool
	records    []recordRow
	mappings   []mappingRow
	templates  []templateRow
	evolutions []evolutionRow
	snapshots  []snapshotRow
}

func (s *fakeStore) insertRecords(_ context.Context, rows []recordRow) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failNext && len(rows) > 0 {
		s.failNext = false
		return errors.New("clickhouse down")
	}
	s.records = append(s.records, rows...)
	return nil
}

func (s *fakeStore) insertMappings(_ context.Context, rows []mappingRow) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.mappings = append(s.mappings, rows...)
	return nil
}

func (s *fakeStore) insertTemplates(_ context.Context, rows []templateRow) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.templates = append(s.templates, rows...)
	return nil
}

func (s *fakeStore) insertEvolutions(_ context.Context, rows []evolutionRow) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.evolutions = append(s.evolutions, rows...)
	return nil
}

func (s *fakeStore) insertSnapshots(_ context.Context, rows []snapshotRow) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.snapshots = append(s.snapshots, rows...)
	return nil
}

func (s *fakeStore) close() error { return nil }

func TestExporter_RoutesRows_RetriesRecords_DepartsOnShutdown(t *testing.T) {
	ctx := context.Background()
	st := &fakeStore{failNext: true}
	cfg := createDefaultConfig()
	cfg.Instance = "c1"
	e, err := newExporter(cfg, zap.NewNop(), st)
	require.NoError(t, err)
	e.cancel = func() {}
	e.done = make(chan struct{})
	close(e.done)

	ld, rows := lp.NewBatch(lp.ScopeOut)
	m := rows.AppendEmpty()
	m.Attributes().PutStr(lp.AttrKind, lp.KindMapping)
	m.Attributes().PutStr(lp.AttrLogID, "l1")
	lp.PutUint(m, lp.AttrPatternID, 7)
	m.SetTimestamp(pcommon.Timestamp(3_600_000_000_000))
	r := rows.AppendEmpty()
	r.Attributes().PutStr(lp.AttrKind, lp.KindRecord)
	r.Attributes().PutStr(lp.AttrInstance, "c1")
	r.Body().SetStr("disk sda full")
	ev := rows.AppendEmpty()
	ev.Attributes().PutStr(lp.AttrKind, lp.KindEvolution)
	lp.PutUint(ev, lp.AttrFromID, 1)
	lp.PutUint(ev, lp.AttrToID, 2)
	d := rows.AppendEmpty()
	d.Attributes().PutStr(lp.AttrKind, lp.KindDeparture)
	d.Attributes().PutStr(lp.AttrInstance, "c1")
	lp.PutUint(d, lp.AttrWindow, 5)
	require.NoError(t, e.ConsumeLogs(ctx, ld))

	assert.Error(t, e.flush(ctx))
	require.NoError(t, e.Shutdown(ctx))

	require.Len(t, st.mappings, 1)
	assert.Equal(t, mappingRow{bucket: 3600, patternID: 7, ts: 3_600_000_000_000, logID: "l1"}, st.mappings[0])
	require.Len(t, st.records, 2)
	assert.Equal(t, lp.KindLine, st.records[0].kind)
	assert.Equal(t, recordRow{ts: 50_000_000_000, instance: "c1", kind: lp.KindDeparture}, st.records[1])
	assert.Equal(t, []evolutionRow{{from: 1, to: 2}}, st.evolutions)
}
