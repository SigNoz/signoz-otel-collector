package signozkafkareceiver

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	"google.golang.org/protobuf/proto"
)

func nestMaps(value pcommon.Value, depth int, key string) {
	for range depth {
		value = value.SetEmptyMap().PutEmpty(key)
	}
	value.SetStr("leaf")
}

func nestSlices(value pcommon.Value, depth int) {
	for range depth {
		value = value.SetEmptySlice().AppendEmpty()
	}
	value.SetInt(7)
}

func newFullLogs() plog.Logs {
	logs := plog.NewLogs()
	resourceLogs := logs.ResourceLogs().AppendEmpty()
	resourceLogs.SetSchemaUrl("https://opentelemetry.io/schemas/1.26.0")
	resourceLogs.Resource().SetDroppedAttributesCount(2)
	resourceLogs.Resource().Attributes().PutStr("service.name", "checkout")

	scopeLogs := resourceLogs.ScopeLogs().AppendEmpty()
	scopeLogs.SetSchemaUrl("https://opentelemetry.io/schemas/1.27.0")
	scopeLogs.Scope().SetName("io.opentelemetry.logback")
	scopeLogs.Scope().SetVersion("2.4.0")
	scopeLogs.Scope().SetDroppedAttributesCount(1)
	scopeLogs.Scope().Attributes().PutBool("scope.enabled", true)

	record := scopeLogs.LogRecords().AppendEmpty()
	record.SetTimestamp(1796634914206857779)
	record.SetObservedTimestamp(1796634914306857779)
	record.SetSeverityNumber(plog.SeverityNumberWarn)
	record.SetSeverityText("WARN")
	record.SetDroppedAttributesCount(3)
	record.SetFlags(plog.DefaultLogRecordFlags.WithIsSampled(true))
	record.SetEventName("payment.retry")
	record.SetTraceID(pcommon.TraceID{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16})
	record.SetSpanID(pcommon.SpanID{8, 7, 6, 5, 4, 3, 2, 1})

	body := record.Body().SetEmptyMap()
	body.PutStr("message", "card declined")
	body.PutInt("attempt", 3)
	body.PutDouble("amount", 12.5)
	body.PutBool("final", false)
	body.PutEmptyBytes("raw").FromRaw([]byte{0xde, 0xad})
	items := body.PutEmptySlice("items")
	items.AppendEmpty().SetStr("sku-1")
	items.AppendEmpty().SetEmptyMap().PutInt("qty", 2)
	body.PutEmpty("missing")

	record.Attributes().PutStr("http.method", "POST")
	record.Attributes().PutEmptyMap("user").PutStr("tier", "gold")

	scopeLogs.LogRecords().AppendEmpty().Body().SetStr("second record")
	logs.ResourceLogs().AppendEmpty().ScopeLogs().AppendEmpty().LogRecords().AppendEmpty()
	return logs
}

func marshalLogs(t *testing.T, logs plog.Logs) []byte {
	buf, err := (&plog.ProtoMarshaler{}).MarshalLogs(logs)
	require.NoError(t, err)
	return buf
}

func logsJSON(t *testing.T, logs plog.Logs) string {
	buf, err := (&plog.JSONMarshaler{}).MarshalLogs(logs)
	require.NoError(t, err)
	return string(buf)
}

func TestOTLPLogsUnmarshaler_Encoding(t *testing.T) {
	assert.Equal(t, defaultEncoding, newOTLPLogsUnmarshaler().Encoding())
}

func TestOTLPLogsUnmarshaler_Unmarshal(t *testing.T) {
	testCases := []struct {
		name          string
		build         func() plog.Logs
		pdataRejected bool
	}{
		{
			name:  "AllFields_DecodedByPdata",
			build: newFullLogs,
		},
		{
			name: "BodyNestedMaps200_FallsBack",
			build: func() plog.Logs {
				logs := plog.NewLogs()
				nestMaps(logs.ResourceLogs().AppendEmpty().ScopeLogs().AppendEmpty().LogRecords().AppendEmpty().Body(), 200, "child")
				return logs
			},
			pdataRejected: true,
		},
		{
			name: "AttributeNestedMaps40_FallsBack",
			build: func() plog.Logs {
				logs := newFullLogs()
				record := logs.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().At(0)
				nestMaps(record.Attributes().PutEmpty("payload"), 40, "inner")
				return logs
			},
			pdataRejected: true,
		},
		{
			name: "BodyNestedSlices60_FallsBack",
			build: func() plog.Logs {
				logs := plog.NewLogs()
				nestSlices(logs.ResourceLogs().AppendEmpty().ScopeLogs().AppendEmpty().LogRecords().AppendEmpty().Body(), 60)
				return logs
			},
			pdataRejected: true,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			expected := testCase.build()
			buf := marshalLogs(t, expected)

			_, pdataErr := (&plog.ProtoUnmarshaler{}).UnmarshalLogs(buf)
			if testCase.pdataRejected {
				require.Error(t, pdataErr)
				assert.Contains(t, pdataErr.Error(), pdataRecursionDepthError)
			} else {
				require.NoError(t, pdataErr)
			}

			actual, err := newOTLPLogsUnmarshaler().Unmarshal(buf)
			require.NoError(t, err)
			assert.Equal(t, logsJSON(t, expected), logsJSON(t, actual))
		})
	}
}

func TestLogsFromProto_MatchesPdata(t *testing.T) {
	testCases := []struct {
		name  string
		build func() plog.Logs
	}{
		{
			name:  "AllFields",
			build: newFullLogs,
		},
		{
			name:  "Empty",
			build: plog.NewLogs,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			buf := marshalLogs(t, testCase.build())

			expected, err := (&plog.ProtoUnmarshaler{}).UnmarshalLogs(buf)
			require.NoError(t, err)

			var data logspb.LogsData
			require.NoError(t, proto.Unmarshal(buf, &data))

			assert.Equal(t, logsJSON(t, expected), logsJSON(t, logsFromProto(&data)))
		})
	}
}

func TestOTLPLogsUnmarshaler_InvalidPayload(t *testing.T) {
	testCases := []struct {
		name    string
		payload []byte
	}{
		{
			name:    "TruncatedVarint_ReturnsError",
			payload: []byte{0x0a, 0xff},
		},
		{
			name:    "NotProtobuf_ReturnsError",
			payload: []byte("{\"resourceLogs\":[]}"),
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			_, err := newOTLPLogsUnmarshaler().Unmarshal(testCase.payload)
			assert.Error(t, err)
		})
	}
}
