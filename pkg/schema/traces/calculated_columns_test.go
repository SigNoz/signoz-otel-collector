package traces

import (
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/pdata/ptrace"
	"google.golang.org/grpc/codes"
)

func TestNewCalculatedColumns(t *testing.T) {
	testCases := []struct {
		name       string
		kind       ptrace.SpanKind
		statusCode ptrace.StatusCode
		attributes map[string]any
		expected   CalculatedColumns
	}{
		{
			name:       "StatusError_SetsHasError",
			kind:       ptrace.SpanKindServer,
			statusCode: ptrace.StatusCodeError,
			expected:   CalculatedColumns{HasError: true},
		},
		{
			name:       "StatusOk_LeavesHasErrorFalse",
			kind:       ptrace.SpanKindServer,
			statusCode: ptrace.StatusCodeOk,
			expected:   CalculatedColumns{},
		},
		{
			name:       "HttpStatusCodeInt_SetsResponseStatusCode",
			kind:       ptrace.SpanKindServer,
			attributes: map[string]any{"http.response.status_code": int64(503)},
			expected:   CalculatedColumns{ResponseStatusCode: "503"},
		},
		{
			name:       "HttpStatusCodeString_SetsResponseStatusCode",
			kind:       ptrace.SpanKindServer,
			attributes: map[string]any{"http.status_code": "404"},
			expected:   CalculatedColumns{ResponseStatusCode: "404"},
		},
		{
			name:       "GrpcStatusCode_SetsResponseStatusCode",
			kind:       ptrace.SpanKindClient,
			attributes: map[string]any{"rpc.grpc.status_code": int64(14)},
			expected:   CalculatedColumns{ResponseStatusCode: "14"},
		},
		{
			name:       "JsonRpcErrorCode_SetsResponseStatusCode",
			kind:       ptrace.SpanKindClient,
			attributes: map[string]any{"rpc.jsonrpc.error_code": "-32601"},
			expected:   CalculatedColumns{ResponseStatusCode: "-32601"},
		},
		{
			name:       "HttpHost_SetsHttpHost",
			kind:       ptrace.SpanKindClient,
			attributes: map[string]any{"http.host": "api.example.com"},
			expected:   CalculatedColumns{HTTPHost: "api.example.com"},
		},
		{
			name:       "NetPeerName_SetsHttpHost",
			kind:       ptrace.SpanKindClient,
			attributes: map[string]any{"net.peer.name": "peer.example.com"},
			expected:   CalculatedColumns{HTTPHost: "peer.example.com"},
		},
		{
			name:       "UrlFull_ClientSpan_SetsExternalUrlAndHostFallback",
			kind:       ptrace.SpanKindClient,
			attributes: map[string]any{"url.full": "https://api.example.com:8080/path"},
			expected: CalculatedColumns{
				HTTPURL:         "https://api.example.com:8080/path",
				ExternalHTTPURL: "api.example.com",
				HTTPHost:        "api.example.com",
			},
		},
		{
			name:       "UrlFull_ServerSpan_SetsHttpUrlOnly",
			kind:       ptrace.SpanKindServer,
			attributes: map[string]any{"url.full": "https://api.example.com/path"},
			expected:   CalculatedColumns{HTTPURL: "https://api.example.com/path"},
		},
		{
			name: "ExplicitHost_UrlFallback_ExplicitHostWins",
			kind: ptrace.SpanKindClient,
			attributes: map[string]any{
				"url.full":  "https://url-host.com/path",
				"http.host": "explicit-host.com",
			},
			expected: CalculatedColumns{
				HTTPURL:         "https://url-host.com/path",
				ExternalHTTPURL: "url-host.com",
				HTTPHost:        "explicit-host.com",
			},
		},
		{
			name:       "HttpMethod_ClientSpan_SetsExternalMethodToo",
			kind:       ptrace.SpanKindClient,
			attributes: map[string]any{"http.request.method": "POST"},
			expected:   CalculatedColumns{HTTPMethod: "POST", ExternalHTTPMethod: "POST"},
		},
		{
			name:       "HttpMethod_ServerSpan_SetsHttpMethodOnly",
			kind:       ptrace.SpanKindServer,
			attributes: map[string]any{"http.method": "GET"},
			expected:   CalculatedColumns{HTTPMethod: "GET"},
		},
		{
			name:       "DbAttributes_SetDbNameAndOperation",
			kind:       ptrace.SpanKindClient,
			attributes: map[string]any{"db.namespace": "orders", "db.operation.name": "SELECT"},
			expected:   CalculatedColumns{DBName: "orders", DBOperation: "SELECT"},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			span := ptrace.NewSpan()
			span.SetKind(testCase.kind)
			span.Status().SetCode(testCase.statusCode)
			require.NoError(t, span.Attributes().FromRaw(testCase.attributes))

			assert.Equal(t, testCase.expected, NewCalculatedColumns(span))
		})
	}
}

func TestNewCalculatedColumnsPrefersCurrentSemconvNames(t *testing.T) {
	span := ptrace.NewSpan()
	span.SetKind(ptrace.SpanKindClient)
	attrs := span.Attributes()
	attrs.PutStr("http.status_code", "400")
	attrs.PutStr("http.response.status_code", "201")
	attrs.PutStr("http.url", "https://legacy.example/path")
	attrs.PutStr("url.full", "https://current.example/path")
	attrs.PutStr("http.method", "POST")
	attrs.PutStr("http.request.method", "GET")
	attrs.PutStr("db.name", "legacy")
	attrs.PutStr("db.namespace", "current")
	attrs.PutStr("db.operation", "legacy-operation")
	attrs.PutStr("db.operation.name", "current-operation")
	attrs.PutStr("net.peer.name", "legacy-peer")
	attrs.PutStr("server.address", "current-peer")

	columns := NewCalculatedColumns(span)

	assert.Equal(t, "201", columns.ResponseStatusCode)
	assert.Equal(t, "https://current.example/path", columns.HTTPURL)
	assert.Equal(t, "current.example", columns.ExternalHTTPURL)
	assert.Equal(t, "GET", columns.HTTPMethod)
	assert.Equal(t, "GET", columns.ExternalHTTPMethod)
	assert.Equal(t, "current", columns.DBName)
	assert.Equal(t, "current-operation", columns.DBOperation)
	assert.Equal(t, "current-peer", columns.HTTPHost)
}

func TestNewCalculatedColumnsResolvesFamiliesLikeTheProcessor(t *testing.T) {
	testCases := []struct {
		name       string
		attrs      map[string]any
		wantDBName string
		wantMethod string
	}{
		{
			name:       "CassandraKeyspaceOnly",
			attrs:      map[string]any{"db.cassandra.keyspace": "orders"},
			wantDBName: "orders",
		},
		{
			name:       "ElasticsearchClusterAndDBName_ClusterWins",
			attrs:      map[string]any{"db.name": "logs-index", "db.elasticsearch.cluster.name": "search-eu"},
			wantDBName: "search-eu",
		},
		{
			name:       "EmptyNamespace_DBName",
			attrs:      map[string]any{"db.namespace": "", "db.name": "inventory"},
			wantDBName: "inventory",
		},
		{
			name:       "EmptyCurrentMethod_OldMethod",
			attrs:      map[string]any{"http.request.method": "", "http.method": "DELETE"},
			wantMethod: "DELETE",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			span := ptrace.NewSpan()
			span.SetKind(ptrace.SpanKindServer)
			require.NoError(t, span.Attributes().FromRaw(testCase.attrs))

			columns := NewCalculatedColumns(span)

			assert.Equal(t, testCase.wantDBName, columns.DBName)
			assert.Equal(t, testCase.wantMethod, columns.HTTPMethod)
		})
	}
}

func TestNewCalculatedColumnsStatusDoesNotDependOnAttributeOrder(t *testing.T) {
	type attr struct {
		name  string
		value any
	}
	testCases := []struct {
		name       string
		attrs      []attr
		wantStatus string
	}{
		{
			name:       "EmptyHTTPStatus_GRPCStatus",
			attrs:      []attr{{"http.response.status_code", ""}, {"rpc.grpc.status_code", "14"}},
			wantStatus: "14",
		},
		{
			name:       "HTTPStatusAndGRPCStatus_GRPCStatusWins",
			attrs:      []attr{{"http.response.status_code", 503}, {"rpc.grpc.status_code", 4}},
			wantStatus: "4",
		},
		{
			name:       "HTTPStatusAndGRPCStatusOK_GRPCStatusWins",
			attrs:      []attr{{"http.response.status_code", 200}, {"rpc.grpc.status_code", 0}},
			wantStatus: "0",
		},
		{
			name:       "OldHTTPStatusAndGRPCStatus_GRPCStatusWins",
			attrs:      []attr{{"http.status_code", "502"}, {"rpc.grpc.status_code", "13"}},
			wantStatus: "13",
		},
		{
			name:       "EmptyGRPCStatus_HTTPStatus",
			attrs:      []attr{{"rpc.grpc.status_code", ""}, {"http.response.status_code", 404}},
			wantStatus: "404",
		},
		{
			name:       "HTTPStatusAndJSONRPCErrorCode_JSONRPCErrorCodeWins",
			attrs:      []attr{{"http.response.status_code", 200}, {"rpc.jsonrpc.error_code", "-32601"}},
			wantStatus: "-32601",
		},
		{
			name:       "HTTPStatusAndIntegerJSONRPCErrorCode_JSONRPCErrorCodeWins",
			attrs:      []attr{{"http.response.status_code", 200}, {"rpc.jsonrpc.error_code", -32700}},
			wantStatus: "-32700",
		},
		{
			name:       "OnlyIntegerJSONRPCErrorCode",
			attrs:      []attr{{"rpc.jsonrpc.error_code", -32000}},
			wantStatus: "-32000",
		},
		{
			name:       "EmptyJSONRPCErrorCode_HTTPStatus",
			attrs:      []attr{{"rpc.jsonrpc.error_code", ""}, {"http.response.status_code", "429"}},
			wantStatus: "429",
		},
		{
			name:       "RPCStatus",
			attrs:      []attr{{"rpc.status_code", "UNAVAILABLE"}},
			wantStatus: "14",
		},
		{
			name:       "RPCResponseStatus",
			attrs:      []attr{{"rpc.response.status_code", "DEADLINE_EXCEEDED"}},
			wantStatus: "4",
		},
		{
			name:       "RPCStatusAndRPCResponseStatus_RPCStatusWins",
			attrs:      []attr{{"rpc.status_code", "NOT_FOUND"}, {"rpc.response.status_code", "INTERNAL"}},
			wantStatus: "5",
		},
		{
			name:       "EmptyRPCStatus_RPCResponseStatus",
			attrs:      []attr{{"rpc.status_code", ""}, {"rpc.response.status_code", "ABORTED"}},
			wantStatus: "10",
		},
		{
			name:       "HTTPStatusAndRPCStatus_HTTPStatusWins",
			attrs:      []attr{{"http.response.status_code", 200}, {"rpc.status_code", "RESOURCE_EXHAUSTED"}},
			wantStatus: "200",
		},
		{
			name:       "HTTPStatusAndRPCResponseStatus_HTTPStatusWins",
			attrs:      []attr{{"http.status_code", 403}, {"rpc.response.status_code", "PERMISSION_DENIED"}},
			wantStatus: "403",
		},
		{
			name:       "GRPCStatusAndRPCResponseStatus_GRPCStatusWins",
			attrs:      []attr{{"rpc.grpc.status_code", 14}, {"rpc.response.status_code", "INTERNAL"}},
			wantStatus: "14",
		},
		{
			name:       "JSONRPCErrorCodeAndRPCResponseStatus_JSONRPCErrorCodeWins",
			attrs:      []attr{{"rpc.jsonrpc.error_code", -32001}, {"rpc.response.status_code", "UNKNOWN"}},
			wantStatus: "-32001",
		},
		{
			name:       "EmptyHTTPStatusAndRPCStatus_RPCStatus",
			attrs:      []attr{{"http.response.status_code", ""}, {"rpc.status_code", "UNIMPLEMENTED"}},
			wantStatus: "12",
		},
		{
			name:       "GRPCSystemAndRPCResponseStatus_Number",
			attrs:      []attr{{"rpc.system", "grpc"}, {"rpc.response.status_code", "FAILED_PRECONDITION"}},
			wantStatus: "9",
		},
		{
			name:       "CurrentGRPCSystemAndRPCStatus_Number",
			attrs:      []attr{{"rpc.system.name", "grpc"}, {"rpc.status_code", "ALREADY_EXISTS"}},
			wantStatus: "6",
		},
		{
			name:       "EmptyRPCSystemAndRPCResponseStatus_Number",
			attrs:      []attr{{"rpc.system", ""}, {"rpc.response.status_code", "DATA_LOSS"}},
			wantStatus: "15",
		},
		{
			name:       "OtherRPCSystemAndGRPCStatusName_Text",
			attrs:      []attr{{"rpc.system", "connect_rpc"}, {"rpc.response.status_code", "OUT_OF_RANGE"}},
			wantStatus: "OUT_OF_RANGE",
		},
		{
			name:       "OtherCurrentRPCSystemAndGRPCStatusName_Text",
			attrs:      []attr{{"rpc.system.name", "apache_dubbo"}, {"rpc.status_code", "OK"}},
			wantStatus: "OK",
		},
		{
			name:       "LowerCaseRPCStatus_Text",
			attrs:      []attr{{"rpc.status_code", "unavailable"}},
			wantStatus: "unavailable",
		},
		{
			name:       "RPCStatusThatIsNotAGRPCName_Text",
			attrs:      []attr{{"rpc.response.status_code", "CANCELED"}},
			wantStatus: "CANCELED",
		},
		{
			name:       "NumberInRPCStatus",
			attrs:      []attr{{"rpc.status_code", "14"}},
			wantStatus: "14",
		},
		{
			name:       "EmptyRPCStatus_GRPCStatus",
			attrs:      []attr{{"rpc.status_code", ""}, {"rpc.grpc.status_code", 5}},
			wantStatus: "5",
		},
		{
			name:       "HTTPStatusAndJSONRPCErrorCodeInRPCStatus_HTTPStatusWins",
			attrs:      []attr{{"rpc.status_code", "-32602"}, {"http.response.status_code", 200}},
			wantStatus: "200",
		},
		{
			name:       "OnlyJSONRPCErrorCodeInRPCStatus",
			attrs:      []attr{{"rpc.status_code", "-32600"}},
			wantStatus: "-32600",
		},
		{
			name:       "EmptyGRPCStatusAndEmptyJSONRPCErrorCode_Zero",
			attrs:      []attr{{"rpc.grpc.status_code", ""}, {"rpc.jsonrpc.error_code", ""}},
			wantStatus: "0",
		},
		{
			name:       "EmptyGRPCStatus_JSONRPCErrorCode",
			attrs:      []attr{{"rpc.grpc.status_code", ""}, {"rpc.jsonrpc.error_code", -32603}},
			wantStatus: "-32603",
		},
		{
			name:       "EmptyRPCStatusAndHTTPStatus_HTTPStatus",
			attrs:      []attr{{"rpc.response.status_code", ""}, {"http.response.status_code", 502}},
			wantStatus: "502",
		},
		{
			name:       "EmptyHTTPStatusAndEmptyGRPCStatus_Zero",
			attrs:      []attr{{"http.response.status_code", ""}, {"rpc.grpc.status_code", ""}},
			wantStatus: "0",
		},
		{
			name:       "OnlyEmptyHTTPStatus_Zero",
			attrs:      []attr{{"http.response.status_code", ""}},
			wantStatus: "0",
		},
		{
			name:       "OnlyEmptyGRPCStatus_Zero",
			attrs:      []attr{{"rpc.grpc.status_code", ""}},
			wantStatus: "0",
		},
	}

	for _, testCase := range testCases {
		for _, order := range []string{"AsListed", "Reversed"} {
			t.Run(testCase.name+"_"+order, func(t *testing.T) {
				span := ptrace.NewSpan()
				span.SetKind(ptrace.SpanKindClient)
				attrs := span.Attributes()
				for i := range testCase.attrs {
					a := testCase.attrs[i]
					if order == "Reversed" {
						a = testCase.attrs[len(testCase.attrs)-1-i]
					}
					require.NoError(t, attrs.PutEmpty(a.name).FromRaw(a.value))
				}

				columns := NewCalculatedColumns(span)

				assert.Equal(t, testCase.wantStatus, columns.ResponseStatusCode)
			})
		}
	}
}

func TestNewCalculatedColumnsURLHostDoesNotDependOnAttributeOrder(t *testing.T) {
	testCases := []struct {
		name                string
		kind                ptrace.SpanKind
		attrs               [][2]string
		wantHTTPURL         string
		wantExternalHTTPURL string
		wantHTTPHost        string
	}{
		{
			name:                "URLFullWithNoHost_HostFromHTTPURL",
			kind:                ptrace.SpanKindClient,
			attrs:               [][2]string{{"url.full", "/checkout"}, {"http.url", "https://orders.example/x"}},
			wantHTTPURL:         "/checkout",
			wantExternalHTTPURL: "orders.example",
			wantHTTPHost:        "orders.example",
		},
		{
			name:                "URLFullThatDoesNotParse_HostFromHTTPURL",
			kind:                ptrace.SpanKindClient,
			attrs:               [][2]string{{"url.full", "http://[::1"}, {"http.url", "https://stock.example:8443/x"}},
			wantHTTPURL:         "http://[::1",
			wantExternalHTTPURL: "stock.example",
			wantHTTPHost:        "stock.example",
		},
		{
			name:                "EmptyURLFull_HostFromHTTPURL",
			kind:                ptrace.SpanKindClient,
			attrs:               [][2]string{{"url.full", ""}, {"http.url", "https://tax.example/rate"}},
			wantHTTPURL:         "https://tax.example/rate",
			wantExternalHTTPURL: "tax.example",
			wantHTTPHost:        "tax.example",
		},
		{
			name:                "HTTPURLWithNoHost_HostFromURLFull",
			kind:                ptrace.SpanKindClient,
			attrs:               [][2]string{{"url.full", "https://pay.example/charge"}, {"http.url", "/charge"}},
			wantHTTPURL:         "https://pay.example/charge",
			wantExternalHTTPURL: "pay.example",
			wantHTTPHost:        "pay.example",
		},
		{
			name:                "BothURLsWithHost_HostFromURLFull",
			kind:                ptrace.SpanKindClient,
			attrs:               [][2]string{{"url.full", "https://new.example/a"}, {"http.url", "https://old.example/a"}},
			wantHTTPURL:         "https://new.example/a",
			wantExternalHTTPURL: "new.example",
			wantHTTPHost:        "new.example",
		},
		{
			name:                "BothURLsWithNoHost_EmptyHost",
			kind:                ptrace.SpanKindClient,
			attrs:               [][2]string{{"url.full", "/a"}, {"http.url", "/b"}},
			wantHTTPURL:         "/a",
			wantExternalHTTPURL: "",
			wantHTTPHost:        "",
		},
		{
			name:                "URLFullThatDoesNotParseAndHTTPURLWithNoHost_URLText",
			kind:                ptrace.SpanKindClient,
			attrs:               [][2]string{{"url.full", "http://[::1"}, {"http.url", "/b"}},
			wantHTTPURL:         "http://[::1",
			wantExternalHTTPURL: "http://[::1",
			wantHTTPHost:        "http://[::1",
		},
		{
			name:                "OnlyURLThatDoesNotParse_URLText",
			kind:                ptrace.SpanKindClient,
			attrs:               [][2]string{{"http.url", "http://[::1"}},
			wantHTTPURL:         "http://[::1",
			wantExternalHTTPURL: "http://[::1",
			wantHTTPHost:        "http://[::1",
		},
		{
			name:                "URLFullWithNoHostAndHostName_HostNameKept",
			kind:                ptrace.SpanKindClient,
			attrs:               [][2]string{{"url.full", "/checkout"}, {"http.url", "https://orders.example/x"}, {"server.address", "gateway.example"}},
			wantHTTPURL:         "/checkout",
			wantExternalHTTPURL: "orders.example",
			wantHTTPHost:        "gateway.example",
		},
		{
			name:                "UpperCaseSchemeURLFull_ItsHost",
			kind:                ptrace.SpanKindClient,
			attrs:               [][2]string{{"url.full", "HTTPS://ship.example/x"}, {"http.url", "https://legacy.example/y"}},
			wantHTTPURL:         "HTTPS://ship.example/x",
			wantExternalHTTPURL: "ship.example",
			wantHTTPHost:        "ship.example",
		},
		{
			name:                "NoSchemeURLWithPort_EmptyHost",
			kind:                ptrace.SpanKindClient,
			attrs:               [][2]string{{"http.url", "cache.example:8443/get"}},
			wantHTTPURL:         "cache.example:8443/get",
			wantExternalHTTPURL: "",
			wantHTTPHost:        "",
		},
		{
			name:                "RelativeURL_EmptyHost",
			kind:                ptrace.SpanKindClient,
			attrs:               [][2]string{{"http.url", "api/v1/users"}},
			wantHTTPURL:         "api/v1/users",
			wantExternalHTTPURL: "",
			wantHTTPHost:        "",
		},
		{
			name:                "OpaqueURL_EmptyHost",
			kind:                ptrace.SpanKindClient,
			attrs:               [][2]string{{"url.full", "mailto:ops@alerts.example"}},
			wantHTTPURL:         "mailto:ops@alerts.example",
			wantExternalHTTPURL: "",
			wantHTTPHost:        "",
		},
		{
			name:                "URLWithTwoSlashesAndNoScheme_ItsHost",
			kind:                ptrace.SpanKindClient,
			attrs:               [][2]string{{"http.url", "//static.example/app.js"}},
			wantHTTPURL:         "//static.example/app.js",
			wantExternalHTTPURL: "static.example",
			wantHTTPHost:        "static.example",
		},
		{
			name:                "URLFullWithPortAndNoHostName_HostFromHTTPURL",
			kind:                ptrace.SpanKindClient,
			attrs:               [][2]string{{"url.full", "https://:443/x"}, {"http.url", "https://refund.example/x"}},
			wantHTTPURL:         "https://:443/x",
			wantExternalHTTPURL: "refund.example",
			wantHTTPHost:        "refund.example",
		},
		{
			name:                "OnlyTextThatIsNotAURL_EmptyHost",
			kind:                ptrace.SpanKindClient,
			attrs:               [][2]string{{"http.url", "not a url"}},
			wantHTTPURL:         "not a url",
			wantExternalHTTPURL: "",
			wantHTTPHost:        "",
		},
		{
			name:                "NotAClientSpan_NoHostFromURL",
			kind:                ptrace.SpanKindServer,
			attrs:               [][2]string{{"url.full", "/checkout"}, {"http.url", "https://orders.example/x"}},
			wantHTTPURL:         "/checkout",
			wantExternalHTTPURL: "",
			wantHTTPHost:        "",
		},
	}

	for _, testCase := range testCases {
		for _, order := range []string{"AsListed", "Reversed"} {
			t.Run(testCase.name+"_"+order, func(t *testing.T) {
				span := ptrace.NewSpan()
				span.SetKind(testCase.kind)
				attrs := span.Attributes()
				for i := range testCase.attrs {
					a := testCase.attrs[i]
					if order == "Reversed" {
						a = testCase.attrs[len(testCase.attrs)-1-i]
					}
					attrs.PutStr(a[0], a[1])
				}

				columns := NewCalculatedColumns(span)

				assert.Equal(t, testCase.wantHTTPURL, columns.HTTPURL)
				assert.Equal(t, testCase.wantExternalHTTPURL, columns.ExternalHTTPURL)
				assert.Equal(t, testCase.wantHTTPHost, columns.HTTPHost)
			})
		}
	}
}

func TestNewCalculatedColumnsHTTPHostFromAListHeader(t *testing.T) {
	type attr struct {
		name  string
		value any
	}
	testCases := []struct {
		name     string
		attrs    []attr
		wantHost string
	}{
		{
			name:     "ListHeader",
			attrs:    []attr{{"http.request.header.host", []any{"shop.example"}}},
			wantHost: "shop.example",
		},
		{
			name:     "ListHeaderBeforePeerName",
			attrs:    []attr{{"http.request.header.host", []any{"cart.example"}}, {"net.peer.name", "10.4.0.7"}},
			wantHost: "cart.example",
		},
		{
			name:     "EmptyListHeader_PeerName",
			attrs:    []attr{{"http.request.header.host", []any{}}, {"net.peer.name", "peer.example"}},
			wantHost: "peer.example",
		},
		{
			name:     "ListHeaderOfEmptyStrings_PeerName",
			attrs:    []attr{{"http.request.header.host", []any{"", ""}}, {"net.peer.name", "ledger.example"}},
			wantHost: "ledger.example",
		},
		{
			name:     "ListHeaderWithEmptyFirstValue_SecondValue",
			attrs:    []attr{{"http.request.header.host", []any{"", "edge.example"}}},
			wantHost: "edge.example",
		},
		{
			name:     "ServerAddressBeforeListHeader",
			attrs:    []attr{{"server.address", "api.example"}, {"http.request.header.host", []any{"lb.example"}}},
			wantHost: "api.example",
		},
		{
			name:     "HTTPHostBeforeServerAddress",
			attrs:    []attr{{"server.address", "shop.example"}, {"http.host", "shop.example:8443"}},
			wantHost: "shop.example:8443",
		},
		{
			name:     "ListHeaderBeforeClientAddress",
			attrs:    []attr{{"client.address", "203.0.113.7"}, {"http.request.header.host", []any{"portal.example"}}},
			wantHost: "portal.example",
		},
		{
			name:     "PeerNameBeforeClientAddress",
			attrs:    []attr{{"client.address", "198.51.100.4"}, {"net.peer.name", "vault.example"}},
			wantHost: "vault.example",
		},
		{
			name:     "OnlyClientAddress",
			attrs:    []attr{{"client.address", "192.0.2.10"}},
			wantHost: "192.0.2.10",
		},
		{
			name:     "TextHeader",
			attrs:    []attr{{"http.request.header.host", "text.example"}, {"net.peer.name", "10.4.0.9"}},
			wantHost: "text.example",
		},
		{
			name:     "EmptyServerAddress_ListHeader",
			attrs:    []attr{{"server.address", ""}, {"http.request.header.host", []any{"mail.example"}}},
			wantHost: "mail.example",
		},
	}

	for _, testCase := range testCases {
		for _, order := range []string{"AsListed", "Reversed"} {
			t.Run(testCase.name+"_"+order, func(t *testing.T) {
				span := ptrace.NewSpan()
				span.SetKind(ptrace.SpanKindServer)
				attrs := span.Attributes()
				for i := range testCase.attrs {
					a := testCase.attrs[i]
					if order == "Reversed" {
						a = testCase.attrs[len(testCase.attrs)-1-i]
					}
					require.NoError(t, attrs.PutEmpty(a.name).FromRaw(a.value))
				}

				columns := NewCalculatedColumns(span)

				assert.Equal(t, testCase.wantHost, columns.HTTPHost)
			})
		}
	}
}

func TestNewCalculatedColumnsWritesTheNumberOfAGRPCStatusName(t *testing.T) {
	testCases := []struct {
		name       string
		status     string
		wantStatus string
	}{
		{name: "OK", status: "OK", wantStatus: "0"},
		{name: "Cancelled", status: "CANCELLED", wantStatus: "1"},
		{name: "Unknown", status: "UNKNOWN", wantStatus: "2"},
		{name: "InvalidArgument", status: "INVALID_ARGUMENT", wantStatus: "3"},
		{name: "DeadlineExceeded", status: "DEADLINE_EXCEEDED", wantStatus: "4"},
		{name: "NotFound", status: "NOT_FOUND", wantStatus: "5"},
		{name: "AlreadyExists", status: "ALREADY_EXISTS", wantStatus: "6"},
		{name: "PermissionDenied", status: "PERMISSION_DENIED", wantStatus: "7"},
		{name: "ResourceExhausted", status: "RESOURCE_EXHAUSTED", wantStatus: "8"},
		{name: "FailedPrecondition", status: "FAILED_PRECONDITION", wantStatus: "9"},
		{name: "Aborted", status: "ABORTED", wantStatus: "10"},
		{name: "OutOfRange", status: "OUT_OF_RANGE", wantStatus: "11"},
		{name: "Unimplemented", status: "UNIMPLEMENTED", wantStatus: "12"},
		{name: "Internal", status: "INTERNAL", wantStatus: "13"},
		{name: "Unavailable", status: "UNAVAILABLE", wantStatus: "14"},
		{name: "DataLoss", status: "DATA_LOSS", wantStatus: "15"},
		{name: "Unauthenticated", status: "UNAUTHENTICATED", wantStatus: "16"},
	}

	for _, testCase := range testCases {
		for _, attr := range [][2]string{{"RPCStatus", "rpc.status_code"}, {"RPCResponseStatus", "rpc.response.status_code"}} {
			t.Run(testCase.name+"_"+attr[0], func(t *testing.T) {
				var code codes.Code
				require.NoError(t, code.UnmarshalJSON([]byte(strconv.Quote(testCase.status))))
				require.Equal(t, strconv.Itoa(int(code)), testCase.wantStatus)

				span := ptrace.NewSpan()
				span.Attributes().PutStr(attr[1], testCase.status)

				assert.Equal(t, testCase.wantStatus, NewCalculatedColumns(span).ResponseStatusCode)
			})
		}
	}
}
