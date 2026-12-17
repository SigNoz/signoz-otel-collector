package signozsignaltometricsconnector

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/ptrace"

	"github.com/SigNoz/signoz-otel-collector/connectors/signozsignaltometricsconnector/program"
)

func TestBuildSpanEnv(t *testing.T) {
	testCases := []struct {
		name      string
		buildSpan func() ptrace.Span
		expected  program.Span
	}{
		{
			name: "ClientSpan_Error",
			buildSpan: func() ptrace.Span {
				span := ptrace.NewSpan()
				span.SetName("GET /search")
				span.SetKind(ptrace.SpanKindClient)
				span.SetTraceID(pcommon.TraceID{0x5b, 0x8e, 0xff, 0xf7, 0x98, 0x03, 0x81, 0x03, 0xd2, 0x69, 0xb6, 0x33, 0x81, 0x3f, 0xc6, 0x0c})
				span.SetSpanID(pcommon.SpanID{0xee, 0xe1, 0x9b, 0x7e, 0xc3, 0xc1, 0xb1, 0x74})
				span.SetParentSpanID(pcommon.SpanID{0xee, 0xe1, 0x9b, 0x7e, 0xc3, 0xc1, 0xb1, 0x73})
				span.TraceState().FromRaw("ot=th:8")
				start := time.Unix(1700000000, 0)
				span.SetStartTimestamp(pcommon.NewTimestampFromTime(start))
				span.SetEndTimestamp(pcommon.NewTimestampFromTime(start.Add(1500 * time.Millisecond)))
				span.Status().SetCode(ptrace.StatusCodeError)
				span.Attributes().PutStr("http.request.method", "GET")
				span.Attributes().PutStr("url.full", "https://search.example.com/q?term=otel")
				span.Attributes().PutInt("http.response.status_code", 503)
				return span
			},
			expected: program.Span{
				Name:               "GET /search",
				KindString:         "Client",
				DurationNano:       1_500_000_000,
				StatusCodeString:   "Error",
				TraceID:            "5b8efff798038103d269b633813fc60c",
				SpanID:             "eee19b7ec3c1b174",
				ParentSpanID:       "eee19b7ec3c1b173",
				TraceState:         "ot=th:8",
				HasError:           true,
				ResponseStatusCode: "503",
				HTTPURL:            "https://search.example.com/q?term=otel",
				HTTPMethod:         "GET",
				HTTPHost:           "search.example.com",
				ExternalHTTPURL:    "search.example.com",
				ExternalHTTPMethod: "GET",
				Attributes: map[string]any{
					"http.request.method":       "GET",
					"url.full":                  "https://search.example.com/q?term=otel",
					"http.response.status_code": int64(503),
				},
				Resource: map[string]any{"service.name": "frontend"},
			},
		},
		{
			name: "ServerSpan_DB_Unset",
			buildSpan: func() ptrace.Span {
				span := ptrace.NewSpan()
				span.SetName("SELECT orders")
				span.SetKind(ptrace.SpanKindServer)
				span.Attributes().PutStr("db.namespace", "shop")
				span.Attributes().PutStr("db.operation.name", "SELECT")
				return span
			},
			expected: program.Span{
				Name:             "SELECT orders",
				KindString:       "Server",
				StatusCodeString: "Unset",
				DBName:           "shop",
				DBOperation:      "SELECT",
				Attributes: map[string]any{
					"db.namespace":      "shop",
					"db.operation.name": "SELECT",
				},
				Resource: map[string]any{"service.name": "frontend"},
			},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			resource := map[string]any{"service.name": "frontend"}

			assert.Equal(t, testCase.expected, buildSpanEnv(resource, testCase.buildSpan()))
		})
	}
}

func TestBuildLogEnv(t *testing.T) {
	testCases := []struct {
		name        string
		buildRecord func() plog.LogRecord
		expected    program.Log
	}{
		{
			name: "StringBody",
			buildRecord: func() plog.LogRecord {
				record := plog.NewLogRecord()
				record.Body().SetStr("payment failed: card declined")
				record.SetSeverityText("ERROR")
				record.SetSeverityNumber(plog.SeverityNumberError)
				record.SetTraceID(pcommon.TraceID{0x0a, 0xf7, 0x65, 0x19, 0x16, 0xcd, 0x43, 0xdd, 0x84, 0x48, 0xeb, 0x21, 0x1c, 0x80, 0x31, 0x9c})
				record.SetSpanID(pcommon.SpanID{0xb7, 0xad, 0x6b, 0x71, 0x69, 0x20, 0x33, 0x31})
				record.Attributes().PutStr("reason", "card_declined")
				return record
			},
			expected: program.Log{
				Body:           "payment failed: card declined",
				SeverityText:   "ERROR",
				SeverityNumber: 17,
				TraceID:        "0af7651916cd43dd8448eb211c80319c",
				SpanID:         "b7ad6b7169203331",
				ScopeName:      "payments.client",
				Attributes:     map[string]any{"reason": "card_declined"},
				Resource:       map[string]any{"service.name": "payments"},
			},
		},
		{
			name: "BytesBody_Raw",
			buildRecord: func() plog.LogRecord {
				record := plog.NewLogRecord()
				record.Body().SetEmptyBytes().FromRaw([]byte("raw line"))
				return record
			},
			expected: program.Log{
				Body:       "raw line",
				ScopeName:  "payments.client",
				Attributes: map[string]any{},
				Resource:   map[string]any{"service.name": "payments"},
			},
		},
		{
			name: "MapBody_JSON",
			buildRecord: func() plog.LogRecord {
				record := plog.NewLogRecord()
				record.Body().SetEmptyMap().PutStr("event", "checkout")
				return record
			},
			expected: program.Log{
				Body:       `{"event":"checkout"}`,
				ScopeName:  "payments.client",
				Attributes: map[string]any{},
				Resource:   map[string]any{"service.name": "payments"},
			},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			resource := map[string]any{"service.name": "payments"}
			scope := pcommon.NewInstrumentationScope()
			scope.SetName("payments.client")

			assert.Equal(t, testCase.expected, buildLogEnv(resource, scope, testCase.buildRecord()))
		})
	}
}
