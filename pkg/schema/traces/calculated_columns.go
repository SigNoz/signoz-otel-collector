package traces

import (
	"net/url"
	"strconv"

	"github.com/SigNoz/signoz-otel-collector/internal/common/semconvfamilies"
	"github.com/SigNoz/signoz-otel-collector/internal/common/spanurl"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/ptrace"
)

var possibleHostAttrs = []string{
	"server.address", "http.host", "client.address",
	"http.request.header.host", "net.peer.name",
}

// The current names of the RPC status, in the order to try them. The value is
// text, for example UNAVAILABLE or -32602.
var rpcStatusCodeNames = []string{"rpc.status_code", "rpc.response.status_code"}

// The gRPC status names, as gRPC spells them, and their numbers. The old
// name rpc.grpc.status_code carries the number, and the readers of
// response_status_code compare it as a number.
var grpcStatusCodeNumbers = map[string]string{
	"OK":                  "0",
	"CANCELLED":           "1",
	"UNKNOWN":             "2",
	"INVALID_ARGUMENT":    "3",
	"DEADLINE_EXCEEDED":   "4",
	"NOT_FOUND":           "5",
	"ALREADY_EXISTS":      "6",
	"PERMISSION_DENIED":   "7",
	"RESOURCE_EXHAUSTED":  "8",
	"FAILED_PRECONDITION": "9",
	"ABORTED":             "10",
	"OUT_OF_RANGE":        "11",
	"UNIMPLEMENTED":       "12",
	"INTERNAL":            "13",
	"UNAVAILABLE":         "14",
	"DATA_LOSS":           "15",
	"UNAUTHENTICATED":     "16",
}

// Read for every span, so the families are resolved one time.
var (
	httpStatusCodeNames = semconvfamilies.Members("http.response.status_code")
	urlNames            = semconvfamilies.Members("url.full")
	httpMethodNames     = semconvfamilies.Members("http.request.method")
	dbNamespaceNames    = semconvfamilies.Members("db.namespace")
	dbOperationNames    = semconvfamilies.Members("db.operation.name")
)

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
	attributes := span.Attributes()

	// An RPC status says more than the HTTP status of its transport, so an
	// RPC status that has a value is kept when the span has both.
	rpcStatusHasValue := false
	if v, ok := semconvfamilies.Value(rpcStatusCodeNames, attributes); ok && v.AsString() != "" {
		columns.ResponseStatusCode = v.AsString()
		if number, ok := grpcStatusCodeNumbers[columns.ResponseStatusCode]; ok {
			columns.ResponseStatusCode = number
		}
		rpcStatusHasValue = true
	}
	// A name with no value does not hide the next name.
	if v, ok := attributes.Get("rpc.grpc.status_code"); ok && !rpcStatusHasValue {
		// Handle both string/int status code in GRPC spans.
		statusString, err := strconv.Atoi(v.Str())
		statusInt := v.Int()
		if err == nil && statusString != 0 {
			statusInt = int64(statusString)
		}
		columns.ResponseStatusCode = strconv.FormatInt(statusInt, 10)
		rpcStatusHasValue = v.Type() != pcommon.ValueTypeStr || v.Str() != ""
	}
	if v, ok := attributes.Get("rpc.jsonrpc.error_code"); ok && !rpcStatusHasValue {
		// The convention defines this code as an integer.
		columns.ResponseStatusCode = v.AsString()
		rpcStatusHasValue = v.AsString() != ""
	}

	if value, ok := semconvfamilies.Value(httpStatusCodeNames, attributes); ok && !rpcStatusHasValue {
		// Handle both string/int http status codes.
		statusString, err := strconv.Atoi(value.Str())
		statusInt := value.Int()
		if err == nil && statusString != 0 {
			statusInt = int64(statusString)
		}
		columns.ResponseStatusCode = strconv.FormatInt(statusInt, 10)
	}

	for _, name := range possibleHostAttrs {
		value, ok := attributes.Get(name)
		if !ok {
			continue
		}
		host := value.Str()
		// The convention defines http.request.header.host as a list of strings.
		if value.Type() == pcommon.ValueTypeSlice {
			for i := 0; i < value.Slice().Len() && host == ""; i++ {
				host = value.Slice().At(i).Str()
			}
		}
		if host != "" {
			columns.HTTPHost = host
			break
		}
	}
	if value, ok := semconvfamilies.Value(urlNames, attributes); ok {
		columns.HTTPURL = value.Str()
		if isClient {
			// The first URL name that has a host gives the host, so a URL
			// with no host does not hide the host of the other URL name.
			host, hostFound := "", false
			for _, name := range urlNames {
				candidate, ok := attributes.Get(name)
				if !ok {
					continue
				}
				if parsedURL, err := spanurl.Parse(candidate.Str()); err == nil && parsedURL.Hostname() != "" {
					host, hostFound = parsedURL.Hostname(), true
					break
				}
			}
			if !hostFound {
				host = value.Str()
				if parsedURL, err := url.Parse(host); err == nil {
					host = parsedURL.Hostname()
				}
			}
			columns.ExternalHTTPURL = host
			if columns.HTTPHost == "" { // skip override if already set using possibleHostAttrs
				columns.HTTPHost = host
			}
		}
	}
	if value, ok := semconvfamilies.Value(httpMethodNames, attributes); ok {
		columns.HTTPMethod = value.Str()
		if isClient {
			columns.ExternalHTTPMethod = value.Str()
		}
	}
	if value, ok := semconvfamilies.Value(dbNamespaceNames, attributes); ok {
		columns.DBName = value.Str()
	}
	if value, ok := semconvfamilies.Value(dbOperationNames, attributes); ok {
		columns.DBOperation = value.Str()
	}

	return columns
}
