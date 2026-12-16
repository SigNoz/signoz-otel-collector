package traces

import (
	"net/url"
	"strconv"

	"github.com/SigNoz/signoz-otel-collector/utils"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/ptrace"
)

var possibleHostAttr = utils.ToLookUpMap([]string{
	"http.host", "server.address", "client.address",
	"http.request.header.host", "net.peer.name",
})

// CalculatedColumns are the columns of the traces table that come from a
// span's kind, status and attributes rather than being stored as attributes.
type CalculatedColumns struct {
	HasError           bool
	ResponseStatusCode string
	HTTPURL            string
	HTTPMethod         string
	HTTPHost           string
	DBName             string
	DBOperation        string
	ExternalHTTPURL    string
	ExternalHTTPMethod string
}

func NewCalculatedColumns(span ptrace.Span) CalculatedColumns {
	columns := CalculatedColumns{HasError: span.Status().Code() == ptrace.StatusCodeError}
	isClient := span.Kind() == ptrace.SpanKindClient

	span.Attributes().Range(func(k string, v pcommon.Value) bool {
		if k == "http.status_code" || k == "http.response.status_code" {
			// Handle both string/int http status codes.
			statusString, err := strconv.Atoi(v.Str())
			statusInt := v.Int()
			if err == nil && statusString != 0 {
				statusInt = int64(statusString)
			}
			columns.ResponseStatusCode = strconv.FormatInt(statusInt, 10)
		} else if (k == "http.url" || k == "url.full") && isClient {
			value := v.Str()
			valueUrl, err := url.Parse(value)
			if err == nil {
				value = valueUrl.Hostname()
			}
			columns.ExternalHTTPURL = value
			columns.HTTPURL = v.Str()
			if columns.HTTPHost == "" { // skip override if already set using possibleHostAttr
				columns.HTTPHost = value
			}
		} else if (k == "http.method" || k == "http.request.method") && isClient {
			columns.ExternalHTTPMethod = v.Str()
			columns.HTTPMethod = v.Str()
		} else if (k == "http.url" || k == "url.full") && !isClient {
			columns.HTTPURL = v.Str()
		} else if (k == "http.method" || k == "http.request.method") && !isClient {
			columns.HTTPMethod = v.Str()
		} else if _, ok := possibleHostAttr[k]; ok {
			columns.HTTPHost = v.Str()
		} else if k == "db.name" || k == "db.namespace" {
			columns.DBName = v.Str()
		} else if k == "db.operation" || k == "db.operation.name" {
			columns.DBOperation = v.Str()
		} else if k == "rpc.grpc.status_code" {
			// Handle both string/int status code in GRPC spans.
			statusString, err := strconv.Atoi(v.Str())
			statusInt := v.Int()
			if err == nil && statusString != 0 {
				statusInt = int64(statusString)
			}
			columns.ResponseStatusCode = strconv.FormatInt(statusInt, 10)
		} else if k == "rpc.jsonrpc.error_code" {
			columns.ResponseStatusCode = v.Str()
		}
		return true
	})

	return columns
}
