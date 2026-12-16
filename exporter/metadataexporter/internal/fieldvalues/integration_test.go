package fieldvalues

import (
	"context"
	"os"
	"sort"
	"testing"
	"time"

	clickhouse "github.com/ClickHouse/clickhouse-go/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/pdata/ptrace"
	"go.opentelemetry.io/collector/pipeline"
	"go.uber.org/zap"

	schemamigrator "github.com/SigNoz/signoz-otel-collector/cmd/signozschemamigrator/schema_migrator"
)

// The integration test needs a ClickHouse server with a cluster for the
// distributed table. It recreates the signoz_metadata database on every node
// of the cluster. FIELDVALUES_CLICKHOUSE_REPLICATED=1 makes replicated tables,
// for a cluster with replicas and a keeper.
//
//	FIELDVALUES_CLICKHOUSE_DSN=tcp://localhost:19000 FIELDVALUES_CLICKHOUSE_CLUSTER=c1 go test -run Integration ./exporter/metadataexporter/internal/fieldvalues/
//
// A nil error of the insert must mean that the keys are in the table: the
// test reads the table right after the flush returns, with no flush of a
// queue of the server.
func TestIntegrationKeysAreInTheTableWhenTheFlushReturns(t *testing.T) {
	dsn := os.Getenv("FIELDVALUES_CLICKHOUSE_DSN")
	if dsn == "" {
		t.Skip("set FIELDVALUES_CLICKHOUSE_DSN to run the ClickHouse integration test")
	}
	cluster := os.Getenv("FIELDVALUES_CLICKHOUSE_CLUSTER")
	if cluster == "" {
		cluster = "c1"
	}
	replicated := os.Getenv("FIELDVALUES_CLICKHOUSE_REPLICATED") != ""
	opts, err := clickhouse.ParseDSN(dsn)
	require.NoError(t, err)
	conn, err := clickhouse.Open(opts)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })

	ctx := context.Background()
	require.NoError(t, conn.Exec(ctx, "DROP DATABASE IF EXISTS signoz_metadata ON CLUSTER "+cluster+" SYNC"))
	require.NoError(t, conn.Exec(ctx, "CREATE DATABASE signoz_metadata ON CLUSTER "+cluster))
	for _, migration := range schemamigrator.MetadataMigrations {
		if migration.MigrationID != 1003 {
			continue
		}
		for _, op := range migration.UpItems {
			op = op.OnCluster(cluster)
			if replicated {
				op = op.WithReplication()
			}
			require.NoError(t, conn.Exec(ctx, op.ToSQL()), op.ToSQL())
		}
	}

	newWriter := func(signal pipeline.Signal, source string, body *BodyJSONLimits) *Writer {
		cfg := DefaultConfig()
		cfg.Source = source
		e, err := New(cfg, Settings{Signal: signal, Conn: conn, Logger: zap.NewNop(), Telemetry: componenttest.NewNopTelemetrySettings(), BodyJSON: body})
		require.NoError(t, err)
		t.Cleanup(e.Shutdown)
		return e
	}
	logs := newWriter(pipeline.SignalLogs, "", &BodyJSONLimits{MaxDepthTraverse: 22, MaxArrayElementsAllowed: 100, MaxKeysAtLevel: 1024})
	audit := newWriter(pipeline.SignalLogs, "audit", nil)
	traces := newWriter(pipeline.SignalTraces, "", nil)

	read := func() []string {
		if replicated {
			require.NoError(t, conn.Exec(ctx, "SYSTEM SYNC REPLICA ON CLUSTER "+cluster+" signoz_metadata.field_keys_v2"))
		}
		rows, err := conn.Query(ctx, `SELECT concat(signal, ' ', source, ' ', metric_name, ' ', field_context, ' ', field_name, ' ', field_data_type, ' ', toString(toDate(max(last_seen), 'UTC')), ' ', toString(count()))
FROM signoz_metadata.distributed_field_keys_v2
GROUP BY signal, source, metric_name, field_context, field_name, field_data_type`)
		require.NoError(t, err)
		defer func() { _ = rows.Close() }()
		var out []string
		for rows.Next() {
			var v string
			require.NoError(t, rows.Scan(&v))
			out = append(out, v)
		}
		require.NoError(t, rows.Err())
		sort.Strings(out)
		return out
	}
	want := func(date string) []string {
		keys := []string{
			"logs   attribute http.method string",
			"logs   attribute http.status int64",
			"logs   body items []json",
			"logs   body items[].sku string",
			"logs   body message string",
			"logs   resource service.name string",
			"logs audit  attribute principal.id string",
			"logs audit  resource service.name string",
			"traces   attribute http.method string",
			"traces   resource service.name string",
			"traces   span has_error bool",
			"traces   span http_method string",
			"traces   span is_remote string",
			"traces   span kind int64",
			"traces   span kind_string string",
			"traces   span name string",
			"traces   span status_code int64",
			"traces   span status_code_string string",
		}
		for i := range keys {
			keys[i] += " " + date + " 1"
		}
		return keys
	}
	push := func(at time.Time) {
		for _, e := range []*Writer{logs, audit, traces} {
			e.now = func() time.Time { return at }
		}
		ld := logsOf(t, map[string]any{"service.name": "checkout"}, map[string]any{"http.method": "GET", "http.status": int64(200)})
		require.NoError(t, ld.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().At(0).Body().SetEmptyMap().FromRaw(map[string]any{
			"message": "order placed",
			"items":   []any{map[string]any{"sku": "a1"}},
		}))
		logs.WriteLogs(ld)
		audit.WriteLogs(logsOf(t, map[string]any{"service.name": "iam"}, map[string]any{"principal.id": "u1"}))
		td := ptrace.NewTraces()
		rs := td.ResourceSpans().AppendEmpty()
		rs.Resource().Attributes().PutStr("service.name", "checkout")
		rs.ScopeSpans().AppendEmpty().Spans().AppendEmpty().Attributes().PutStr("http.method", "GET")
		traces.WriteTraces(td)
		for _, e := range []*Writer{logs, audit, traces} {
			e.flushKeys(context.Background(), keysFlushTimeout)
		}
	}

	// The days are inside the TTL of the table.
	day := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, -3).Add(12 * time.Hour)
	push(day)
	assert.Equal(t, want(day.Format(time.DateOnly)), read())

	push(day.Add(time.Hour))
	assert.Equal(t, want(day.Format(time.DateOnly)), read(), "a key is written once a day")

	push(day.Add(24 * time.Hour))
	require.NoError(t, conn.Exec(ctx, "OPTIMIZE TABLE signoz_metadata.field_keys_v2 ON CLUSTER "+cluster+" FINAL"))
	assert.Equal(t, want(day.AddDate(0, 0, 1).Format(time.DateOnly)), read(), "the row of the next day replaces the row of the day before")
}
