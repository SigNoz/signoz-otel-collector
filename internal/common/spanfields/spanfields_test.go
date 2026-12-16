package spanfields

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/pdata/pcommon"
)

func TestCalculate(t *testing.T) {
	testCases := []struct {
		name  string
		kind  int8
		attrs map[string]any
		want  Calculated
	}{
		{
			name:  "StatusCode_FromInt",
			kind:  2,
			attrs: map[string]any{"http.status_code": 404},
			want:  Calculated{ResponseStatusCode: "404"},
		},
		{
			name:  "StatusCode_FromString",
			kind:  2,
			attrs: map[string]any{"http.response.status_code": "503"},
			want:  Calculated{ResponseStatusCode: "503"},
		},
		{
			name:  "StatusCode_FromStringThatIsNotANumber",
			kind:  2,
			attrs: map[string]any{"http.status_code": "OK"},
			want:  Calculated{ResponseStatusCode: "0"},
		},
		{
			name:  "StatusCode_FromDouble",
			kind:  2,
			attrs: map[string]any{"http.status_code": 200.0},
			want:  Calculated{ResponseStatusCode: "0"},
		},
		{
			name:  "GRPCStatusCode_FromString",
			kind:  2,
			attrs: map[string]any{"rpc.grpc.status_code": "2"},
			want:  Calculated{ResponseStatusCode: "2"},
		},
		{
			name:  "ClientSpan_HostFromTheURL",
			kind:  3,
			attrs: map[string]any{"url.full": "https://api.example.com:8080/path", "http.request.method": "POST"},
			want: Calculated{
				HTTPURL: "https://api.example.com:8080/path", ExternalHTTPURL: "api.example.com", HTTPHost: "api.example.com",
				HTTPMethod: "POST", ExternalHTTPMethod: "POST",
			},
		},
		{
			name:  "ServerSpan_URLAndMethodOnly",
			kind:  2,
			attrs: map[string]any{"http.url": "https://api.example.com/path", "http.method": "GET"},
			want:  Calculated{HTTPURL: "https://api.example.com/path", HTTPMethod: "GET"},
		},
		{
			name:  "HostAttribute_WinsOverTheURLHost",
			kind:  3,
			attrs: map[string]any{"server.address": "explicit-host.com", "url.full": "https://url-host.com/path"},
			want:  Calculated{HTTPHost: "explicit-host.com", HTTPURL: "https://url-host.com/path", ExternalHTTPURL: "url-host.com"},
		},
		{
			name:  "DatabaseFields",
			kind:  3,
			attrs: map[string]any{"db.namespace": "orders", "db.operation.name": "SELECT"},
			want:  Calculated{DBName: "orders", DBOperation: "SELECT"},
		},
		{
			name:  "GRPCAndJSONRPCStatusCodes",
			kind:  2,
			attrs: map[string]any{"rpc.grpc.status_code": 14},
			want:  Calculated{ResponseStatusCode: "14"},
		},
		{
			name:  "JSONRPCErrorCode",
			kind:  2,
			attrs: map[string]any{"rpc.jsonrpc.error_code": "-32600"},
			want:  Calculated{ResponseStatusCode: "-32600"},
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			attrs := pcommon.NewMap()
			require.NoError(t, attrs.FromRaw(testCase.attrs))
			assert.Equal(t, testCase.want, Calculate(attrs, testCase.kind))
		})
	}
}

func TestIsRemote(t *testing.T) {
	assert.Equal(t, "unknown", IsRemote(0))
	assert.Equal(t, "no", IsRemote(hasIsRemoteMask))
	assert.Equal(t, "yes", IsRemote(hasIsRemoteMask|isRemoteMask))
	assert.Equal(t, "unknown", IsRemote(isRemoteMask), "the remote bit counts only with the has-remote bit")
}
