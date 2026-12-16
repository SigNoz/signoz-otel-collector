package traces

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/pdata/ptrace"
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
