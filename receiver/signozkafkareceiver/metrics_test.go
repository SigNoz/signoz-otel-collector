package signozkafkareceiver

import (
	"context"
	"sync"
	"testing"

	"github.com/IBM/sarama"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/consumer/consumertest"
	"go.opentelemetry.io/collector/pdata/ptrace"
	"go.opentelemetry.io/collector/receiver/receiverhelper"
	"go.opentelemetry.io/collector/receiver/receivertest"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.opentelemetry.io/otel/sdk/metric/metricdata/metricdatatest"
	"go.uber.org/zap"

	"github.com/SigNoz/signoz-otel-collector/receiver/signozkafkareceiver/internal/metadata"
	"github.com/SigNoz/signoz-otel-collector/receiver/signozkafkareceiver/internal/metadatatest"
)

func deepSpanTraces(t *testing.T) []byte {
	traces := ptrace.NewTraces()
	span := traces.ResourceSpans().AppendEmpty().ScopeSpans().AppendEmpty().Spans().AppendEmpty()
	nestMaps(span.Attributes().PutEmpty("request"), 40, "params")
	buf, err := (&ptrace.ProtoMarshaler{}).MarshalTraces(traces)
	require.NoError(t, err)
	return buf
}

func TestTracesConsumerGroupHandler_UnmarshalErrorsMetric(t *testing.T) {
	testCases := []struct {
		name     string
		messages func(t *testing.T) [][]byte
		expected []metricdata.DataPoint[int64]
	}{
		{
			name: "InvalidPayload_CountedAsOther",
			messages: func(*testing.T) [][]byte {
				return [][]byte{[]byte("!@#")}
			},
			expected: []metricdata.DataPoint[int64]{
				{Value: 1, Attributes: attribute.NewSet(attribute.String("reason", "other"))},
			},
		},
		{
			name: "NestedSpanAttributes_CountedAsRecursionDepth",
			messages: func(t *testing.T) [][]byte {
				return [][]byte{deepSpanTraces(t)}
			},
			expected: []metricdata.DataPoint[int64]{
				{Value: 1, Attributes: attribute.NewSet(attribute.String("reason", "recursion_depth"))},
			},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			tel := componenttest.NewTelemetry()
			t.Cleanup(func() { require.NoError(t, tel.Shutdown(context.Background())) })

			obsrecv, err := receiverhelper.NewObsReport(receiverhelper.ObsReportSettings{ReceiverCreateSettings: receivertest.NewNopSettings(metadata.Type)})
			require.NoError(t, err)
			metrics, err := NewKafkaReceiverMetrics(tel.NewTelemetrySettings())
			require.NoError(t, err)
			handler := tracesConsumerGroupHandler{
				unmarshaler:  newPdataTracesUnmarshaler(&ptrace.ProtoUnmarshaler{}, defaultEncoding),
				logger:       zap.NewNop(),
				ready:        make(chan bool),
				nextConsumer: consumertest.NewNop(),
				obsrecv:      obsrecv,
				baseConsumerGroupHandler: baseConsumerGroupHandler{
					metrics: metrics,
				},
			}

			for _, message := range testCase.messages(t) {
				groupClaim := &testConsumerGroupClaim{messageChan: make(chan *sarama.ConsumerMessage)}
				wg := sync.WaitGroup{}
				wg.Add(1)
				go func() {
					defer wg.Done()
					assert.Error(t, handler.ConsumeClaim(testConsumerGroupSession{ctx: context.Background()}, groupClaim))
				}()
				groupClaim.messageChan <- &sarama.ConsumerMessage{Value: message}
				close(groupClaim.messageChan)
				wg.Wait()
			}

			metadatatest.AssertEqualSignozkafkareceiverUnmarshalErrors(t, tel, testCase.expected, metricdatatest.IgnoreTimestamp())
		})
	}
}
