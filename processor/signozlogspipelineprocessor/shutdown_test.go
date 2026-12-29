package signozlogspipelineprocessor

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/consumer/consumertest"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/processor"
	"go.opentelemetry.io/collector/processor/processortest"

	"github.com/SigNoz/signoz-otel-collector/processor/signozlogspipelineprocessor/internal/metadata"
)

const addOperatorConf = `
  operators:
    - type: add
      field: attributes.test
      value: testValue
`

func startProcessor(t *testing.T, ctx context.Context, confYaml string, next consumer.Logs) processor.Logs {
	t.Helper()

	proc, err := NewFactory().CreateLogs(
		context.Background(),
		processortest.NewNopSettings(metadata.Type),
		parseProcessorConfig(t, confYaml), next,
	)
	require.NoError(t, err)
	require.NoError(t, proc.Start(ctx, nil))
	return proc
}

func TestShutdownDeliversAcceptedLogs(t *testing.T) {
	const batches, perBatch = 80, 100

	sink := new(consumertest.LogsSink)
	slowSink, err := consumer.NewLogs(func(ctx context.Context, ld plog.Logs) error {
		time.Sleep(time.Millisecond)
		return sink.ConsumeLogs(ctx, ld)
	})
	require.NoError(t, err)

	proc := startProcessor(t, context.Background(), addOperatorConf, slowSink)
	for range batches {
		require.NoError(t, proc.ConsumeLogs(context.Background(), makeLogs(perBatch)))
	}
	require.NoError(t, proc.Shutdown(context.Background()))

	require.Equal(t, batches*perBatch, sink.LogRecordCount())
}

func TestCancelledStartContextKeepsProcessing(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	sink := new(consumertest.LogsSink)
	proc := startProcessor(t, ctx, addOperatorConf, sink)
	cancel()

	accepted := make(chan struct{})
	go func() {
		defer close(accepted)
		for range 200 {
			_ = proc.ConsumeLogs(context.Background(), makeLogs(1))
		}
	}()
	select {
	case <-accepted:
	case <-time.After(5 * time.Second):
		t.Error("ConsumeLogs blocked after the start context was cancelled")
	}
	shutdownCtx, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	require.NoError(t, proc.Shutdown(shutdownCtx))

	require.Equal(t, 200, sink.LogRecordCount())
}

func TestShutdownStopsDrainingWhenContextIsDone(t *testing.T) {
	release := make(chan struct{})
	blockedSink, err := consumer.NewLogs(func(context.Context, plog.Logs) error {
		<-release
		return nil
	})
	require.NoError(t, err)

	proc := startProcessor(t, context.Background(), addOperatorConf, blockedSink)
	require.NoError(t, proc.ConsumeLogs(context.Background(), makeLogs(100)))

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	time.AfterFunc(100*time.Millisecond, func() { close(release) })
	require.NoError(t, proc.Shutdown(ctx))
}

func TestFailedLogDoesNotDropRestOfBatch(t *testing.T) {
	sink := new(consumertest.LogsSink)
	proc := startProcessor(t, context.Background(), `
  operators:
    - type: json_parser
      parse_from: body
      parse_to: attributes
`, sink)

	ld := makeLogs(80)
	ld.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().At(56).Body().SetStr("not json")
	require.NoError(t, proc.ConsumeLogs(context.Background(), ld))
	require.NoError(t, proc.Shutdown(context.Background()))

	require.Equal(t, 80, sink.LogRecordCount())
}

func makeLogs(count int) plog.Logs {
	ld := plog.NewLogs()
	records := ld.ResourceLogs().AppendEmpty().ScopeLogs().AppendEmpty().LogRecords()
	for range count {
		records.AppendEmpty().Body().SetStr(`{"a":"b"}`)
	}
	return ld
}
