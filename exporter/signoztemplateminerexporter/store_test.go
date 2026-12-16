package signoztemplateminerexporter

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	schemamigrator "github.com/SigNoz/signoz-otel-collector/cmd/signozschemamigrator/schema_migrator"
)

// TestClickhouseStore_TwoInstances runs against the ClickHouse at
// TEMPLATEMINER_CLICKHOUSE_DSN and is skipped without it.
func TestClickhouseStore_TwoInstances(t *testing.T) {
	dsn := os.Getenv("TEMPLATEMINER_CLICKHOUSE_DSN")
	if dsn == "" {
		t.Skip("TEMPLATEMINER_CLICKHOUSE_DSN not set")
	}
	ctx := context.Background()
	db := fmt.Sprintf("templateminer_test_%d", time.Now().UnixNano())

	cfg := createDefaultConfig()
	cfg.DSN = dsn
	cfg.Database = db
	cfg.Window = time.Second
	cfg.Grace = time.Second
	cfg.SnapshotEvery = 1

	admin, err := newClickhouseStore(dsn, db, cfg.Window)
	require.NoError(t, err)
	require.NoError(t, admin.conn.Exec(ctx, "CREATE DATABASE "+db))
	createTables(t, admin, db, cfg.Window)
	t.Cleanup(func() {
		_ = admin.conn.Exec(context.Background(), "DROP DATABASE "+db)
		_ = admin.close()
	})

	instances := make([]*reconciler, 2)
	for i := range instances {
		c := *cfg
		c.Instance = fmt.Sprintf("collector-%d", i)
		st, err := newClickhouseStore(dsn, db, c.Window)
		require.NoError(t, err)
		instances[i], err = newReconciler(&c, zap.NewNop(), st)
		require.NoError(t, err)
		t.Cleanup(func() { _ = st.close() })
	}
	stepAll := func(n int) {
		for i := 0; i < n; i++ {
			time.Sleep(time.Second)
			for _, r := range instances {
				require.NoError(t, r.step(ctx))
			}
		}
	}

	stepAll(1)
	now := time.Now()
	heldA := process(t, instances[0], now, "user 42 logged in from 10.0.0.1", "payment 77 failed: card declined")
	heldB := process(t, instances[1], now, "user 7 logged in from 10.0.0.2", "payment 12 failed: card declined")
	process(t, instances[0], now, "task 1 alpha ok")
	process(t, instances[1], now.Add(time.Second), "task 2 alpha ok")
	process(t, instances[0], now.Add(2*time.Second), "task 3 beta ok")
	stepAll(5)

	stateA, err := instances[0].canon.State()
	require.NoError(t, err)
	stateB, err := instances[1].canon.State()
	require.NoError(t, err)
	assert.Equal(t, stateA, stateB)

	ids := map[string]uint64{}
	rows, err := admin.conn.Query(ctx, "SELECT log_id, pattern_id FROM "+db+".distributed_log_pattern_mappings")
	require.NoError(t, err)
	for rows.Next() {
		var logID string
		var id uint64
		require.NoError(t, rows.Scan(&logID, &id))
		ids[logID] = id
	}
	require.NoError(t, rows.Err())
	require.Len(t, ids, 7)
	assert.Equal(t, ids[heldA[0]], ids[heldB[0]])
	assert.Equal(t, ids[heldA[1]], ids[heldB[1]])
	assert.NotEqual(t, ids[heldA[0]], ids[heldA[1]])

	live := liveIDs(t, instances[0])
	changes, err := instances[0].store.latestChanges(ctx)
	require.NoError(t, err)
	require.NotEmpty(t, changes)
	for from, to := range changes {
		assert.True(t, live[to], "change %d -> %d points to a dropped pattern", from, to)
	}

	var templates uint64
	require.NoError(t, admin.conn.QueryRow(ctx, "SELECT uniqExact(pattern_id) FROM "+db+".distributed_log_pattern_templates FINAL").Scan(&templates))
	assert.GreaterOrEqual(t, templates, uint64(2))
}

// createTables creates the schema migrator's pattern tables in db on a single
// node: each distributed table becomes a plain table with its local table's
// engine, and window_id uses the test's window.
func createTables(t *testing.T, st *clickhouseStore, db string, window time.Duration) {
	t.Helper()
	var migration *schemamigrator.SchemaMigrationRecord
	for i := range schemamigrator.LogsMigrations {
		if schemamigrator.LogsMigrations[i].MigrationID == 2009 {
			migration = &schemamigrator.LogsMigrations[i]
		}
	}
	require.NotNil(t, migration)
	var local schemamigrator.TableEngine
	for _, item := range migration.UpItems {
		op, ok := item.(schemamigrator.CreateTableOperation)
		require.True(t, ok)
		op.Database = db
		if _, ok := op.Engine.(schemamigrator.Distributed); ok {
			op.Engine = local
		}
		local = op.Engine
		sql := strings.ReplaceAll(op.ToSQL(), "toUnixTimestamp(inserted_at), 10)", fmt.Sprintf("toUnixTimestamp(inserted_at), %d)", int(window.Seconds())))
		require.NoError(t, st.conn.Exec(context.Background(), sql))
	}
}
