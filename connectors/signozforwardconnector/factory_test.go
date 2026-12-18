package signozforwardconnector

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/connector/connectortest"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/consumer/consumertest"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/pdata/ptrace"
)

func logs(lines ...string) plog.Logs {
	ld := plog.NewLogs()
	lrs := ld.ResourceLogs().AppendEmpty().ScopeLogs().AppendEmpty().LogRecords()
	for _, line := range lines {
		lrs.AppendEmpty().Body().SetStr(line)
	}
	return ld
}

// blockingSink holds every batch until release is closed, so the queue
// fills; entered receives once per batch it starts holding.
type blockingSink struct {
	consumertest.LogsSink
	entered chan struct{}
	release chan struct{}
}

func (s *blockingSink) ConsumeLogs(ctx context.Context, ld plog.Logs) error {
	s.entered <- struct{}{}
	<-s.release
	return s.LogsSink.ConsumeLogs(ctx, ld)
}

func (s *blockingSink) Capabilities() consumer.Capabilities {
	return consumer.Capabilities{MutatesData: false}
}

func TestConsumeLogs(t *testing.T) {
	testCases := []struct {
		name      string
		queueSize int64
		batches   []plog.Logs
		wantLines int
	}{
		{name: "FitsQueue_AllForwarded", queueSize: 3, batches: []plog.Logs{logs("disk sda full", "disk sdb full"), logs("user 42 logged in")}, wantLines: 3},
		{name: "InFlightFillsQueue_RestDroppedWithoutError", queueSize: 1, batches: []plog.Logs{logs("cache warmup done"), logs("payment 1 failed", "payment 2 failed"), logs("user 7 logged in")}, wantLines: 1},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			ctx := context.Background()
			sink := &blockingSink{entered: make(chan struct{}, len(testCase.batches)), release: make(chan struct{})}
			cfg := createDefaultConfig()
			q := cfg.QueueBatchConfig.Get()
			q.QueueSize = testCase.queueSize
			c, err := createLogsToLogs(ctx, connectortest.NewNopSettings(NewFactory().Type()), cfg, sink)
			require.NoError(t, err)
			require.NoError(t, c.Start(ctx, componenttest.NewNopHost()))
			var release sync.Once
			t.Cleanup(func() { release.Do(func() { close(sink.release) }) })

			first := make(chan error, 1)
			go func() { first <- c.ConsumeLogs(ctx, testCase.batches[0]) }()
			select {
			case err := <-first:
				assert.NoError(t, err)
			case <-time.After(5 * time.Second):
				require.FailNow(t, "ConsumeLogs waited for the next consumer")
			}
			select {
			case <-sink.entered:
			case <-time.After(5 * time.Second):
				require.FailNow(t, "first batch never reached the next consumer")
			}
			for _, b := range testCase.batches[1:] {
				assert.NoError(t, c.ConsumeLogs(ctx, b))
			}
			release.Do(func() { close(sink.release) })
			require.NoError(t, c.Shutdown(ctx))
			assert.Eventually(t, func() bool { return sink.LogRecordCount() == testCase.wantLines }, 5*time.Second, 10*time.Millisecond)
		})
	}
}

func TestConsumeTracesAndMetrics_Forwarded(t *testing.T) {
	ctx := context.Background()
	set := connectortest.NewNopSettings(NewFactory().Type())
	traceSink, metricSink := &consumertest.TracesSink{}, &consumertest.MetricsSink{}
	tc, err := createTracesToTraces(ctx, set, createDefaultConfig(), traceSink)
	require.NoError(t, err)
	mc, err := createMetricsToMetrics(ctx, set, createDefaultConfig(), metricSink)
	require.NoError(t, err)
	require.NoError(t, tc.Start(ctx, componenttest.NewNopHost()))
	require.NoError(t, mc.Start(ctx, componenttest.NewNopHost()))

	td := ptrace.NewTraces()
	td.ResourceSpans().AppendEmpty().ScopeSpans().AppendEmpty().Spans().AppendEmpty().SetName("GET /cart")
	md := pmetric.NewMetrics()
	md.ResourceMetrics().AppendEmpty().ScopeMetrics().AppendEmpty().Metrics().AppendEmpty().SetEmptyGauge().DataPoints().AppendEmpty().SetIntValue(3)
	assert.NoError(t, tc.ConsumeTraces(ctx, td))
	assert.NoError(t, mc.ConsumeMetrics(ctx, md))
	require.NoError(t, tc.Shutdown(ctx))
	require.NoError(t, mc.Shutdown(ctx))

	assert.Equal(t, 1, traceSink.SpanCount())
	assert.Equal(t, 1, metricSink.DataPointCount())
}
