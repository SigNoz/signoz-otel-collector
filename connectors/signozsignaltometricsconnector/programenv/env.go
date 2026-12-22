// Package programenv is the contract between the SigNoz backend, which writes
// the condition and value of a signoz_signal_to_metrics definition as expr
// programs, and the connector, which runs them.
package programenv

import (
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/ptrace"

	tracesschema "github.com/SigNoz/signoz-otel-collector/pkg/schema/traces"
	"github.com/SigNoz/signoz-otel-collector/utils"
)

// Env is a struct a program is compiled against and run on.
type Env interface {
	Span | Log
}

// Span is the env of a program that runs on a span. A field is named after
// the traces table column users filter on and holds the value that column
// stores. Renaming or retyping one breaks the definitions the backend has
// stored.
type Span struct {
	Name string `expr:"name"`
	// KindString is 'Server', not SPAN_KIND_SERVER.
	KindString       string `expr:"kind_string"`
	DurationNano     uint64 `expr:"duration_nano"`
	StatusCodeString string `expr:"status_code_string"`
	TraceID          string `expr:"trace_id"`
	SpanID           string `expr:"span_id"`
	ParentSpanID     string `expr:"parent_span_id"`
	TraceState       string `expr:"trace_state"`

	HasError           bool   `expr:"has_error"`
	ResponseStatusCode string `expr:"response_status_code"`
	HTTPURL            string `expr:"http_url"`
	HTTPMethod         string `expr:"http_method"`
	HTTPHost           string `expr:"http_host"`
	DBName             string `expr:"db_name"`
	DBOperation        string `expr:"db_operation"`
	ExternalHTTPURL    string `expr:"external_http_url"`
	ExternalHTTPMethod string `expr:"external_http_method"`

	Attributes map[string]any `expr:"attributes"`
	Resource   map[string]any `expr:"resource"`
}

func NewSpan(rawSpanResourceAttributes map[string]any, span ptrace.Span) Span {
	columns := tracesschema.NewCalculatedColumns(span)

	return Span{
		Name:             span.Name(),
		KindString:       span.Kind().String(),
		DurationNano:     uint64(span.EndTimestamp() - span.StartTimestamp()),
		StatusCodeString: span.Status().Code().String(),
		TraceID:          utils.TraceIDToHexOrEmptyString(span.TraceID()),
		SpanID:           utils.SpanIDToHexOrEmptyString(span.SpanID()),
		ParentSpanID:     utils.SpanIDToHexOrEmptyString(span.ParentSpanID()),
		TraceState:       span.TraceState().AsRaw(),

		HasError:           columns.HasError,
		ResponseStatusCode: columns.ResponseStatusCode,
		HTTPURL:            columns.HTTPURL,
		HTTPMethod:         columns.HTTPMethod,
		HTTPHost:           columns.HTTPHost,
		DBName:             columns.DBName,
		DBOperation:        columns.DBOperation,
		ExternalHTTPURL:    columns.ExternalHTTPURL,
		ExternalHTTPMethod: columns.ExternalHTTPMethod,

		Attributes: span.Attributes().AsRaw(),
		Resource:   rawSpanResourceAttributes,
	}
}

// Log is the env of a program that runs on a log record, with the logs
// table's column names and values. What Span says of its fields holds here.
type Log struct {
	Body           string `expr:"body"`
	SeverityText   string `expr:"severity_text"`
	SeverityNumber uint8  `expr:"severity_number"`
	TraceID        string `expr:"trace_id"`
	SpanID         string `expr:"span_id"`
	ScopeName      string `expr:"scope_name"`

	Attributes map[string]any `expr:"attributes"`
	Resource   map[string]any `expr:"resource"`
}

func NewLog(rawLogResourceAttributes map[string]any, scope pcommon.InstrumentationScope, record plog.LogRecord) Log {
	return Log{
		Body:           stringifyBody(record.Body()),
		SeverityText:   record.SeverityText(),
		SeverityNumber: uint8(record.SeverityNumber()),
		TraceID:        utils.TraceIDToHexOrEmptyString(record.TraceID()),
		SpanID:         utils.SpanIDToHexOrEmptyString(record.SpanID()),
		ScopeName:      scope.Name(),

		Attributes: record.Attributes().AsRaw(),
		Resource:   rawLogResourceAttributes,
	}
}

// stringifyBody returns the body as the logs exporter stores it: bytes as
// they are, not base64.
func stringifyBody(body pcommon.Value) string {
	if body.Type() == pcommon.ValueTypeBytes {
		return string(body.Bytes().AsRaw())
	}
	return body.AsString()
}
