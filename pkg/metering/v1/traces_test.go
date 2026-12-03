package v1

import (
	"fmt"
	"testing"

	"github.com/SigNoz/signoz-otel-collector/pkg/pdatagen/ptracesgen"
	schema "github.com/SigNoz/signoz-otel-collector/pkg/schema/traces"
	"github.com/stretchr/testify/assert"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/ptrace"
	"go.uber.org/zap"
)

func TestTracesSizeWithNoEvents(t *testing.T) {
	traces := ptracesgen.Generate(
		ptracesgen.WithSpanCount(1),
		ptracesgen.WithResourceAttributeCount(1),
		// 4: SPAN_KIND_PRODUCER
		ptracesgen.WithSpanKind(ptrace.SpanKindProducer),
		ptracesgen.WithResourceAttributeStringValue("test"),
	)

	meter := NewTraces(zap.NewNop())
	size := meter.Size(traces)

	assert.Equal(t, 406, size)
}

func TestTracesSizeWithNoEventAndSigNozResource(t *testing.T) {
	traces := ptracesgen.Generate(
		ptracesgen.WithSpanCount(1),
		ptracesgen.WithResourceAttributeCount(1),
		ptracesgen.WithSpanKind(ptrace.SpanKindProducer),
		ptracesgen.WithResourceAttributeStringValue("test"),
	)
	// adding signoz resource attribute shouldn't affect the calculation
	traces.ResourceSpans().At(0).Resource().Attributes().PutStr("signoz.workspace.internal.test", "signoz-test")

	meter := NewTraces(zap.NewNop())
	size := meter.Size(traces)

	assert.Equal(t, 406, size)
}

func TestTracesSizeWithNoEventAndSigNozLLMPricingSpanAttributes(t *testing.T) {
	traces := ptracesgen.Generate(
		ptracesgen.WithSpanCount(1),
		ptracesgen.WithResourceAttributeCount(1),
		ptracesgen.WithSpanKind(ptrace.SpanKindProducer),
		ptracesgen.WithResourceAttributeStringValue("test"),
	)
	// costs written by the pricing processor shouldn't affect the calculation
	attrs := traces.ResourceSpans().At(0).ScopeSpans().At(0).Spans().At(0).Attributes()
	attrs.PutDouble("signoz.gen_ai.usage.input_tokens.cost", 0.0042)
	attrs.PutDouble("signoz.gen_ai.usage.tokens.cost", 0.0113)

	meter := NewTraces(zap.NewNop())
	size := meter.Size(traces)

	assert.Equal(t, 406, size)
}

func TestTracesSizeWithEvents(t *testing.T) {
	traces := ptracesgen.Generate(
		ptracesgen.WithSpanCount(1),
		ptracesgen.WithResourceAttributeCount(1),
		ptracesgen.WithEventCount(2),
		// 4: SPAN_KIND_PRODUCER
		ptracesgen.WithSpanKind(ptrace.SpanKindProducer),
		ptracesgen.WithResourceAttributeStringValue("test"),
	)

	meter := NewTraces(zap.NewNop())
	size := meter.Size(traces)

	assert.Equal(t, 540, size)
}

func TestTracesSizeWith2SpansAnd2EventsAnd2ResourceAttributes(t *testing.T) {
	traces := ptracesgen.Generate(
		ptracesgen.WithSpanCount(2),
		ptracesgen.WithResourceAttributeCount(2),
		ptracesgen.WithEventCount(2),
		// 4: SPAN_KIND_PRODUCER
		ptracesgen.WithSpanKind(ptrace.SpanKindProducer),
		ptracesgen.WithResourceAttributeStringValue("test"),
	)

	meter := NewTraces(zap.NewNop())

	b, _ := (&ptrace.JSONMarshaler{}).MarshalTraces(traces)
	fmt.Println(string(b))
	size := meter.Size(traces)

	assert.Equal(t, 1120, size)
}

func TestTracesSizeWith2SpansAnd2EventsAnd2ResourceAttributesAndAttributes(t *testing.T) {
	traces := ptracesgen.Generate(
		ptracesgen.WithSpanCount(2),
		ptracesgen.WithResourceAttributeCount(2),
		ptracesgen.WithEventCount(2),
		ptracesgen.WithSpanKind(ptrace.SpanKindClient),
		ptracesgen.WithResourceAttributeStringValue("test"),
		ptracesgen.WithAttributes(map[string]any{
			"float64": 342.5,
			"int64":   int64(342),
			"string":  "attribute",
			"bool":    false,
		}),
	)

	meter := NewTraces(zap.NewNop())

	b, _ := (&ptrace.JSONMarshaler{}).MarshalTraces(traces)
	fmt.Println(string(b))
	size := meter.Size(traces)

	assert.Equal(t, 1368, size)
}

func TestTracesSizeWithBoolAttributes(t *testing.T) {
	traces := ptracesgen.Generate(
		ptracesgen.WithSpanCount(1),
		ptracesgen.WithResourceAttributeCount(1),
		ptracesgen.WithSpanKind(ptrace.SpanKindClient),
		ptracesgen.WithResourceAttributeStringValue("test"),
		ptracesgen.WithAttributes(map[string]any{
			"bool1": false,
			"bool2": true,
		}),
	)

	meter := NewTraces(zap.NewNop())
	b, _ := (&ptrace.JSONMarshaler{}).MarshalTraces(traces)
	fmt.Println(string(b))
	size := meter.Size(traces)

	assert.Equal(t, 451, size)
}

// The meter keeps the size of the references of a span with no links and of
// the events of a span with no events. They must equal the sizes that the
// encode gives for real IDs.
func TestTracesSizesKeptForSpansWithNoLinksAndNoEvents(t *testing.T) {
	meter := NewTraces(zap.NewNop()).(*traces)
	traceID := pcommon.TraceID([16]byte{0xde, 0xad, 0xbe, 0xef, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12})
	spanID := pcommon.SpanID([8]byte{0xca, 0xfe, 1, 2, 3, 4, 5, 6})
	for _, parent := range []pcommon.SpanID{{}, spanID} {
		for _, trace := range []pcommon.TraceID{{}, traceID} {
			refs, err := schema.NewOtelSpanRefs(ptrace.NewSpanLinkSlice(), parent, trace)
			assert.NoError(t, err)
			assert.Equal(t, meter.Sizer.SizeOfOtelSpanRefs(refs), meter.sizeOfRefsWithNoLinks[refsIndex(parent, trace)])
		}
	}
	events, _ := schema.NewEventsAndErrorEvents(ptrace.NewSpanEventSlice(), "service", false)
	assert.Equal(t, meter.Sizer.SizeOfEvents(events), meter.sizeOfNoEvents)
}
