package clickhousetracesexporter

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/pdata/ptrace"
)

type resourceConn struct {
	driver.Conn
	failTable string

	mtx  sync.Mutex
	rows map[string]int
}

func (c *resourceConn) PrepareBatch(_ context.Context, query string, _ ...driver.PrepareBatchOption) (driver.Batch, error) {
	table := strings.FieldsFunc(strings.SplitN(query, ".", 2)[1], func(r rune) bool { return r == ' ' || r == '(' || r == '\n' || r == '\t' })[0]

	return &resourceBatch{conn: c, table: table}, nil
}

func (c *resourceConn) Select(context.Context, any, string, ...any) error { return nil }
func (c *resourceConn) Exec(context.Context, string, ...any) error        { return nil }
func (c *resourceConn) Close() error                                      { return nil }

type resourceBatch struct {
	driver.Batch
	conn  *resourceConn
	table string
	rows  int
}

func (b *resourceBatch) Append(...any) error {
	b.rows++

	return nil
}

func (b *resourceBatch) Abort() error { return nil }
func (b *resourceBatch) Close() error { return nil }
func (b *resourceBatch) Send() error {
	if b.table == b.conn.failTable {
		return errors.New("insert refused")
	}

	b.conn.mtx.Lock()
	defer b.conn.mtx.Unlock()
	b.conn.rows[b.table] += b.rows

	return nil
}

func TestPushTracesWritesResourceAgainAfterFailure(t *testing.T) {
	conn := &resourceConn{failTable: defaultResourceTableV3, rows: map[string]int{}}
	exporter := setupTestExporter(t, conn)
	defer func() { _ = exporter.Shutdown(context.Background()) }()

	td := ptrace.NewTraces()
	td.ResourceSpans().AppendEmpty().ScopeSpans().AppendEmpty().Spans().AppendEmpty().SetName("span")

	require.Error(t, exporter.pushTraceData(context.Background(), td))
	assert.Zero(t, conn.rows[defaultResourceTableV3])

	conn.failTable = ""
	require.NoError(t, exporter.pushTraceData(context.Background(), td))
	assert.Equal(t, 1, conn.rows[defaultResourceTableV3])

	require.NoError(t, exporter.pushTraceData(context.Background(), td))
	assert.Equal(t, 1, conn.rows[defaultResourceTableV3])
}
