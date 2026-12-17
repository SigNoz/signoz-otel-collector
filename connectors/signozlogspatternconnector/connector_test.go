package signozlogspatternconnector

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/consumer/consumertest"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.uber.org/zap"

	"github.com/SigNoz/signoz-otel-collector/constants"
	lp "github.com/SigNoz/signoz-otel-collector/pkg/logspattern"
)

func logs(lines ...string) plog.Logs {
	ld := plog.NewLogs()
	lrs := ld.ResourceLogs().AppendEmpty().ScopeLogs().AppendEmpty().LogRecords()
	for i, line := range lines {
		lr := lrs.AppendEmpty()
		lr.Body().SetStr(line)
		lr.Attributes().PutStr(constants.LogIDAttributeKey, string(rune('a'+i)))
	}
	return ld
}

func TestConsumeLogs(t *testing.T) {
	testCases := []struct {
		name      string
		queueSize int
		batches   []plog.Logs
		wantLines int
	}{
		{name: "FitsQueue_AllForwarded", queueSize: 10, batches: []plog.Logs{logs("x", "y"), logs("z")}, wantLines: 3},
		{name: "OverQueue_BatchDropped", queueSize: 2, batches: []plog.Logs{logs("x", "y", "z")}, wantLines: 0},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			sink := &consumertest.LogsSink{}
			c := newConnector(&Config{QueueSize: testCase.queueSize}, zap.NewNop(), sink)
			for _, b := range testCase.batches {
				require.NoError(t, c.ConsumeLogs(context.Background(), b))
			}
			require.NoError(t, c.Start(context.Background(), nil))
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			require.NoError(t, c.Shutdown(ctx))
			assert.Equal(t, testCase.wantLines, sink.LogRecordCount())
			for _, ld := range sink.AllLogs() {
				sl := ld.ResourceLogs().At(0).ScopeLogs().At(0)
				assert.Equal(t, lp.ScopeLocal, sl.Scope().Name())
				assert.NotEmpty(t, lp.Str(sl.LogRecords().At(0), lp.AttrLogID))
			}
		})
	}
}
