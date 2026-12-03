package v1

import (
	"math"
	"strings"
	"testing"

	"github.com/SigNoz/signoz-otel-collector/constants"
	"github.com/SigNoz/signoz-otel-collector/pkg/metering"
	"github.com/SigNoz/signoz-otel-collector/pkg/pdatagen/plogsgen"
	"github.com/SigNoz/signoz-otel-collector/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.uber.org/zap"
)

func TestLogsSize(t *testing.T) {
	logs := plogsgen.Generate(
		plogsgen.WithLogRecordCount(10),
		plogsgen.WithResourceAttributeCount(8),
		// 100 bytes
		plogsgen.WithBody("Lorem ipsum dolor sit amet consectetur adipiscing elit, enim suscipit nullam aenean mattis senectus."),
		// 20 bytes
		plogsgen.WithResourceAttributeStringValue("Lorem ipsum euismod."),
	)

	meter := NewLogs(zap.NewNop())
	size := meter.Size(logs)
	// 8 * [ 10(key) + 20(value) + 5("":"") ] + 2({}) + 7(,)
	assert.Equal(t, 10*(8*(10+20+5)+7+2+2+100), size)
}

func TestLogsSizeExcludesUncountedFields(t *testing.T) {
	logs := plogsgen.Generate(
		plogsgen.WithLogRecordCount(10),
		plogsgen.WithResourceAttributeCount(8),
		// 100 bytes
		plogsgen.WithBody("Lorem ipsum dolor sit amet consectetur adipiscing elit, enim suscipit nullam aenean mattis senectus."),
		// 20 bytes
		plogsgen.WithResourceAttributeStringValue("Lorem ipsum euismod."),
	)
	large := strings.Repeat("x", 10000)
	resourceLogs := logs.ResourceLogs().At(0)
	resourceLogs.SetSchemaUrl(large)
	resourceLogs.Resource().SetDroppedAttributesCount(7)
	scopeLogs := resourceLogs.ScopeLogs().At(0)
	scopeLogs.SetSchemaUrl(large)
	scopeLogs.Scope().SetName(large)
	scopeLogs.Scope().SetVersion(large)
	scopeLogs.Scope().Attributes().PutStr("scope.attribute", large)
	scopeLogs.Scope().SetDroppedAttributesCount(7)
	records := scopeLogs.LogRecords()
	for i := 0; i < records.Len(); i++ {
		record := records.At(i)
		record.SetSeverityText(large)
		record.SetSeverityNumber(plog.SeverityNumberFatal4)
		record.SetEventName(large)
		record.SetTraceID(pcommon.TraceID{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16})
		record.SetSpanID(pcommon.SpanID{1, 2, 3, 4, 5, 6, 7, 8})
		record.SetFlags(plog.DefaultLogRecordFlags.WithIsSampled(true))
		record.SetDroppedAttributesCount(7)
	}

	meter := NewLogs(zap.NewNop())
	// Same as TestLogsSize: only body, log attributes and resource attributes count.
	assert.Equal(t, 10*(8*(10+20+5)+7+2+2+100), meter.Size(logs))
}

func TestLogsSizeWithExcludedSigNozResources(t *testing.T) {
	logs := plogsgen.Generate(
		plogsgen.WithLogRecordCount(10),
		plogsgen.WithResourceAttributeCount(8),
		// 100 bytes
		plogsgen.WithBody("Lorem ipsum dolor sit amet consectetur adipiscing elit, enim suscipit nullam aenean mattis senectus."),
		// 20 bytes
		plogsgen.WithResourceAttributeStringValue("Lorem ipsum euismod."),
	)
	// adding signoz resource shouldn't affect the calculation
	logs.ResourceLogs().At(0).Resource().Attributes().PutStr("signoz.workspace.internal.test", "signoz-test")

	meter := NewLogs(zap.NewNop())
	size := meter.Size(logs)
	// 8 * [ 10(key) + 20(value) + 5("":"") ] + 2({}) + 7(,)
	assert.Equal(t, 10*(8*(10+20+5)+7+2+2+100), size)
}

func TestLogsSizeWithExcludedSigNozInternalAttrs(t *testing.T) {
	logs := plogsgen.Generate(
		plogsgen.WithLogRecordCount(10),
		plogsgen.WithResourceAttributeCount(8),
		// 100 bytes
		plogsgen.WithBody("Lorem ipsum dolor sit amet consectetur adipiscing elit, enim suscipit nullam aenean mattis senectus."),
		// 20 bytes
		plogsgen.WithResourceAttributeStringValue("Lorem ipsum euismod."),
	)
	record := logs.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().At(0)
	record.Attributes().PutStr(constants.OriginalBodyAttributeKey, `{"msg":"Lorem ipsum dolor sit amet consectetur adipiscing elit"}`)

	meter := NewLogs(zap.NewNop())
	assert.Equal(t, 10*(8*(10+20+5)+7+2+2+100), meter.Size(logs))

	record.Attributes().PutStr("k", "v")
	assert.Equal(t, 10*(8*(10+20+5)+7+2+2+100)+7, meter.Size(logs))
}

func TestLogsSizeWithNonFiniteAttrs(t *testing.T) {
	logs := plogsgen.Generate(
		plogsgen.WithLogRecordCount(1),
		plogsgen.WithResourceAttributeCount(0),
		plogsgen.WithBody(""),
	)
	attrs := logs.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().At(0).Attributes()
	attrs.PutStr("a", "b")
	attrs.PutDouble("nan", math.NaN())
	attrs.PutDouble("inf", math.Inf(1))

	meter := NewLogs(zap.NewNop())
	// resource {} (2) + attributes {"a":"b","inf":null,"nan":null} (31)
	assert.Equal(t, 2+31, meter.Size(logs))
}

func benchmarkLogsSize(b *testing.B, expectedSize int, options ...plogsgen.GenerationOption) {
	b.Helper()

	logs := plogsgen.Generate(options...)
	meter := NewLogs(zap.NewNop())

	b.ReportAllocs()
	b.ResetTimer()
	for n := 0; n < b.N; n++ {
		size := meter.Size(logs)
		assert.Equal(b, expectedSize, size)
	}
}

func BenchmarkLogsSize_20000_20(b *testing.B) {
	benchmarkLogsSize(
		b,
		16660000,
		plogsgen.WithLogRecordCount(20000),
		plogsgen.WithResourceAttributeCount(20),
		// 100 bytes
		plogsgen.WithBody("Lorem ipsum dolor sit amet consectetur adipiscing elit, enim suscipit nullam aenean mattis senectus."),
		// 20 bytes
		plogsgen.WithResourceAttributeStringValue("Lorem ipsum euismod."),
	)
}

func BenchmarkLogsSize_100000_20(b *testing.B) {
	benchmarkLogsSize(
		b,
		83300000,
		plogsgen.WithLogRecordCount(100000),
		plogsgen.WithResourceAttributeCount(20),
		// 100 bytes
		plogsgen.WithBody("Lorem ipsum dolor sit amet consectetur adipiscing elit, enim suscipit nullam aenean mattis senectus."),
		// 20 bytes
		plogsgen.WithResourceAttributeStringValue("Lorem ipsum euismod."),
	)
}

// sizeByEncode is the size of a log record as the JSON encoders give it. The
// meter must return the same number without the encode.
func sizeByEncode(rl plog.ResourceLogs) int {
	sizer := metering.NewJSONSizer(zap.NewNop(),
		metering.WithExcludePattern(metering.ExcludeSigNozWorkspaceResourceAttrs),
		metering.WithExcludePattern(metering.ExcludeSigNozInternalAttrPrefix),
	)
	total := 0
	resourceSize := sizer.SizeOfMapStringAny(rl.Resource().Attributes().AsRaw())
	for j := 0; j < rl.ScopeLogs().Len(); j++ {
		records := rl.ScopeLogs().At(j).LogRecords()
		for k := 0; k < records.Len(); k++ {
			attrs := records.At(k).Attributes().AsRaw()
			utils.SanitizeJSON(attrs)
			total += resourceSize + sizer.SizeOfMapStringAny(attrs) + len([]byte(records.At(k).Body().AsString()))
		}
	}
	return total
}

func TestLogsSizeEqualsEncodedSize(t *testing.T) {
	bodies := []any{
		"plain text <b>&</b> \"quoted\" \\ end",
		"",
		int64(-42),
		3.5,
		true,
		[]byte{1, 2, 3, 4, 5},
		map[string]any{"message": "user <a&b> \"x\"\n\tdone", "http": map[string]any{"status": int64(200), "latency": 1.5e-9, "ok": true, "tags": []any{"a", int64(1), 2.5, nil}}},
		map[string]any{"big": 1e30, "nan": math.NaN(), "bytes": []byte{}, "control": "\x01", "broken": "\xff"},
		[]any{"x", map[string]any{"y": "é日本😀"}},
		map[string]any{},
	}
	attributes := []map[string]any{
		{},
		{"http.method": "GET", "http.status_code": int64(200), "ratio": 0.25, "ok": false, "url": "/a?b=1&c=<2>"},
		{"nan": math.NaN(), "inf": math.Inf(1), "huge": 1e300, "small": 1.5e-9, "signoz.workspace.key": "skip"},
		{"list": []any{"a", int64(1)}, "map": map[string]any{"k": "v"}, "raw": []byte("abc"), "line": "a\nb", "bell": "\a"},
	}
	ld := plog.NewLogs()
	rl := ld.ResourceLogs().AppendEmpty()
	require.NoError(t, rl.Resource().Attributes().FromRaw(map[string]any{"service.name": "svc", "signoz.workspace.id": "x"}))
	records := rl.ScopeLogs().AppendEmpty().LogRecords()
	for _, body := range bodies {
		for _, attrs := range attributes {
			record := records.AppendEmpty()
			require.NoError(t, record.Body().FromRaw(body))
			require.NoError(t, record.Attributes().FromRaw(attrs))
		}
	}
	require.Equal(t, sizeByEncode(rl), NewLogs(zap.NewNop()).SizePerResource(rl))
}
