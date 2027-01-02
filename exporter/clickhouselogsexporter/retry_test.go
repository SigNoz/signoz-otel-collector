package clickhouselogsexporter

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/pdata/plog"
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

func TestPushLogsDoesNotWriteLogsWhenAnotherTableFails(t *testing.T) {
	testCases := []struct {
		name  string
		table string
	}{
		{name: "ResourceFails", table: distributedLogsResourceV2},
		{name: "AttributeKeysFail", table: distributedLogsAttributeKeys},
		{name: "ResourceKeysFail", table: distributedLogsResourceKeys},
		{name: "TagAttributesFail", table: distributedTagAttributesV2},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			conn := &fakeConn{failTable: testCase.table, sent: map[string]int{}}
			exporter := setupTestExporter(t, conn)

			ld := plog.NewLogs()
			ld.ResourceLogs().AppendEmpty().ScopeLogs().AppendEmpty().LogRecords().AppendEmpty().Body().SetStr("log")

			require.Error(t, exporter.pushToClickhouse(context.Background(), ld))
			assert.Zero(t, conn.sent[distributedLogsTableV2])

			conn.failTable = ""
			require.NoError(t, exporter.pushToClickhouse(context.Background(), ld))
			assert.Equal(t, 1, conn.sent[distributedLogsTableV2])
		})
	}
}
