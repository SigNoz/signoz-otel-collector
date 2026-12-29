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

type fakeConn struct {
	driver.Conn
	failTable string

	mtx  sync.Mutex
	sent map[string]int
}

func (c *fakeConn) PrepareBatch(_ context.Context, query string, _ ...driver.PrepareBatchOption) (driver.Batch, error) {
	table := strings.FieldsFunc(strings.SplitN(query, ".", 2)[1], func(r rune) bool { return r == ' ' || r == '(' || r == '\n' || r == '\t' })[0]

	return &fakeBatch{conn: c, table: table}, nil
}

func (c *fakeConn) Select(context.Context, any, string, ...any) error { return nil }
func (c *fakeConn) Exec(context.Context, string, ...any) error        { return nil }
func (c *fakeConn) Close() error                                      { return nil }

type fakeBatch struct {
	driver.Batch
	conn  *fakeConn
	table string
}

func (b *fakeBatch) Append(...any) error { return nil }
func (b *fakeBatch) Abort() error        { return nil }
func (b *fakeBatch) Close() error        { return nil }
func (b *fakeBatch) Send() error {
	if b.table == b.conn.failTable {
		return errors.New("insert refused")
	}

	b.conn.mtx.Lock()
	defer b.conn.mtx.Unlock()
	b.conn.sent[b.table]++

	return nil
}

func TestPushTracesDoesNotWriteSpansWhenAnotherTableFails(t *testing.T) {
	testCases := []struct {
		name  string
		table string
	}{
		{name: "ErrorIndexFails", table: defaultErrorTable},
		{name: "ResourceFails", table: defaultResourceTableV3},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			conn := &fakeConn{failTable: testCase.table, sent: map[string]int{}}
			exporter := setupTestExporter(t, conn)
			defer func() { _ = exporter.Shutdown(context.Background()) }()

			td := ptrace.NewTraces()
			td.ResourceSpans().AppendEmpty().ScopeSpans().AppendEmpty().Spans().AppendEmpty().SetName("span")

			require.Error(t, exporter.pushTraceData(context.Background(), td))
			assert.Zero(t, conn.sent[defaultIndexTableV3])

			conn.failTable = ""
			require.NoError(t, exporter.pushTraceData(context.Background(), td))
			assert.Equal(t, 1, conn.sent[defaultIndexTableV3])
		})
	}
}
