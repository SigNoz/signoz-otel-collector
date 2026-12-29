package signozclickhousemetrics

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/metric/noop"
	"go.uber.org/zap"

	internalmetadata "github.com/SigNoz/signoz-otel-collector/exporter/signozclickhousemetrics/internal/metadata"
	"github.com/SigNoz/signoz-otel-collector/pkg/pdatagen/pmetricsgen"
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

func TestPushMetricsDoesNotWriteSamplesWhenTimeSeriesFail(t *testing.T) {
	cfg := createDefaultConfig().(*Config)
	conn := &fakeConn{failTable: cfg.TimeSeriesTable, sent: map[string]int{}}
	exp, err := NewClickHouseExporter(
		WithLogger(zap.NewNop()),
		WithConfig(cfg),
		WithConn(conn),
		WithMeter(noop.NewMeterProvider().Meter(internalmetadata.ScopeName)),
	)
	require.NoError(t, err)

	md := pmetricsgen.GenerateSumMetrics(1, 1, 1, 1, 1, 0, 0)

	require.Error(t, exp.PushMetrics(context.Background(), md))
	assert.Zero(t, conn.sent[cfg.SamplesTable])

	conn.failTable = ""
	require.NoError(t, exp.PushMetrics(context.Background(), md))
	assert.Equal(t, 1, conn.sent[cfg.SamplesTable])
}
