package signozkafkareceiver

import (
	"context"
	"errors"
	"testing"

	"github.com/IBM/sarama"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/consumer/consumertest"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/receiver/receiverhelper"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/metric/noop"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.opentelemetry.io/otel/sdk/metric/metricdata/metricdatatest"
	"go.uber.org/zap"

	"github.com/SigNoz/signoz-otel-collector/receiver/signozkafkareceiver/internal/metadata"
	"github.com/SigNoz/signoz-otel-collector/receiver/signozkafkareceiver/internal/metadatatest"
)

func nestMap(m pcommon.Map, depth int) {
	for range depth {
		m = m.PutEmptyMap("k")
	}
	m.PutStr("leaf", "x")
}

// logsWithBodyDepths builds one resource and scope with a record per depth, each tagged idx.
func logsWithBodyDepths(service string, depths ...int) plog.Logs {
	ld := plog.NewLogs()
	rl := ld.ResourceLogs().AppendEmpty()
	rl.Resource().Attributes().PutStr("service.name", service)
	sl := rl.ScopeLogs().AppendEmpty()
	sl.Scope().SetName("scope-" + service)
	for i, depth := range depths {
		record := sl.LogRecords().AppendEmpty()
		record.Attributes().PutInt("idx", int64(i))
		nestMap(record.Body().SetEmptyMap(), depth)
	}
	return ld
}

func marshalLogs(t *testing.T, ld plog.Logs) []byte {
	t.Helper()
	buf, err := (&plog.ProtoMarshaler{}).MarshalLogs(ld)
	require.NoError(t, err)
	return buf
}

type keptRecord struct {
	service string
	idx     int64
}

func keptRecords(ld plog.Logs) []keptRecord {
	var out []keptRecord
	for i := 0; i < ld.ResourceLogs().Len(); i++ {
		rl := ld.ResourceLogs().At(i)
		service, _ := rl.Resource().Attributes().Get("service.name")
		for j := 0; j < rl.ScopeLogs().Len(); j++ {
			records := rl.ScopeLogs().At(j).LogRecords()
			for k := 0; k < records.Len(); k++ {
				idx, _ := records.At(k).Attributes().Get("idx")
				out = append(out, keptRecord{service: service.Str(), idx: idx.Int()})
			}
		}
	}
	return out
}

func TestOTLPLogsUnmarshaler(t *testing.T) {
	testCases := []struct {
		name        string
		buf         func(t *testing.T) []byte
		wantKept    []keptRecord
		wantDropped int
		wantErr     bool
	}{
		{
			name:     "ShallowRecords_AllKept",
			buf:      func(t *testing.T) []byte { return marshalLogs(t, logsWithBodyDepths("checkout", 1, 2, 3)) },
			wantKept: []keptRecord{{"checkout", 0}, {"checkout", 1}, {"checkout", 2}},
		},
		{
			name:        "DeepRecord_OnlyItDropped",
			buf:         func(t *testing.T) []byte { return marshalLogs(t, logsWithBodyDepths("payments", 2, 40, 3)) },
			wantKept:    []keptRecord{{"payments", 0}, {"payments", 2}},
			wantDropped: 1,
		},
		{
			name: "DeepResourceAttribute_OnlyThatResourceDropped",
			buf: func(t *testing.T) []byte {
				ld := logsWithBodyDepths("cart", 1, 2)
				nestMap(ld.ResourceLogs().At(0).Resource().Attributes().PutEmptyMap("deep"), 40)
				logsWithBodyDepths("search", 1).ResourceLogs().MoveAndAppendTo(ld.ResourceLogs())
				return marshalLogs(t, ld)
			},
			wantKept:    []keptRecord{{"search", 0}},
			wantDropped: 2,
		},
		{
			name:        "AllRecordsDeep_AllDropped",
			buf:         func(t *testing.T) []byte { return marshalLogs(t, logsWithBodyDepths("email", 40, 50)) },
			wantDropped: 2,
		},
		{
			name:    "CorruptMessage_Fails",
			buf:     func(*testing.T) []byte { return []byte("!@#") },
			wantErr: true,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			logs, err := newOTLPLogsUnmarshaler().Unmarshal(testCase.buf(t))

			var droppedErr *droppedLogRecordsError
			isDropped := errors.As(err, &droppedErr)
			switch {
			case testCase.wantErr:
				assert.Error(t, err)
				assert.False(t, isDropped)
				return
			case testCase.wantDropped == 0:
				assert.NoError(t, err)
			default:
				require.True(t, isDropped, "err: %v", err)
				assert.Equal(t, testCase.wantDropped, droppedErr.dropped)
			}
			assert.Equal(t, testCase.wantKept, keptRecords(logs))
		})
	}
}

func TestLogsConsumerGroupHandler_DeepRecord_DroppedAndCounted(t *testing.T) {
	tel := componenttest.NewTelemetry()
	t.Cleanup(func() { require.NoError(t, tel.Shutdown(context.Background())) })
	settings := metadatatest.NewSettings(tel)
	telemetryBuilder, err := metadata.NewTelemetryBuilder(settings.TelemetrySettings)
	require.NoError(t, err)
	obsrecv, err := receiverhelper.NewObsReport(receiverhelper.ObsReportSettings{ReceiverCreateSettings: settings})
	require.NoError(t, err)
	metrics, err := NewKafkaReceiverMetrics(noop.NewMeterProvider().Meter(metadata.ScopeName))
	require.NoError(t, err)
	sink := &consumertest.LogsSink{}
	c := logsConsumerGroupHandler{
		id:               settings.ID,
		unmarshaler:      newOTLPLogsUnmarshaler(),
		logger:           zap.NewNop(),
		ready:            make(chan bool),
		nextConsumer:     sink,
		obsrecv:          obsrecv,
		telemetryBuilder: telemetryBuilder,
		receiverAttr:     metric.WithAttributeSet(attribute.NewSet(attribute.String("receiver", settings.ID.String()))),
		baseConsumerGroupHandler: baseConsumerGroupHandler{
			metrics: metrics,
		},
	}

	groupClaim := &testConsumerGroupClaim{messageChan: make(chan *sarama.ConsumerMessage)}
	done := make(chan error)
	go func() { done <- c.ConsumeClaim(testConsumerGroupSession{ctx: context.Background()}, groupClaim) }()
	groupClaim.messageChan <- &sarama.ConsumerMessage{Value: marshalLogs(t, logsWithBodyDepths("inventory", 1, 40, 2))}
	close(groupClaim.messageChan)
	require.NoError(t, <-done)

	require.Len(t, sink.AllLogs(), 1)
	assert.Equal(t, []keptRecord{{"inventory", 0}, {"inventory", 2}}, keptRecords(sink.AllLogs()[0]))
	metadatatest.AssertEqualSignozkafkareceiverDroppedLogRecords(t, tel, []metricdata.DataPoint[int64]{
		{Value: 1, Attributes: attribute.NewSet(attribute.String("receiver", settings.ID.String()))},
	}, metricdatatest.IgnoreTimestamp())
}
