package semconvfamilies

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/pdata/pcommon"
)

func TestMembers(t *testing.T) {
	testCases := []struct {
		name string
		key  string
		want []string
	}{
		{
			name: "CurrentName_WholeFamily",
			key:  "db.namespace",
			want: []string{"db.namespace", "db.elasticsearch.cluster.name", "db.name", "db.cassandra.keyspace", "db.hbase.namespace"},
		},
		{
			name: "OldName_WholeFamily",
			key:  "peer.service",
			want: []string{"service.peer.name", "peer.service"},
		},
		{
			name: "NoFamily_OnlyTheName",
			key:  "tenant.tier",
			want: []string{"tenant.tier"},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			assert.Equal(t, testCase.want, Members(testCase.key))
		})
	}
}

func TestValue(t *testing.T) {
	testCases := []struct {
		name      string
		names     []string
		span      map[string]any
		resource  map[string]any
		want      any
		wantFound bool
	}{
		{
			name:      "BothNames_CurrentWins",
			names:     []string{"db.system.name", "db.system"},
			span:      map[string]any{"db.system": "mssql", "db.system.name": "microsoft.sql_server"},
			want:      "microsoft.sql_server",
			wantFound: true,
		},
		{
			name:      "EmptyCurrent_OldValue",
			names:     []string{"http.request.method", "http.method"},
			span:      map[string]any{"http.request.method": "", "http.method": "PATCH"},
			want:      "PATCH",
			wantFound: true,
		},
		{
			name:      "EmptyCurrentOnResource_OldOnResource",
			names:     []string{"deployment.environment.name", "deployment.environment"},
			resource:  map[string]any{"deployment.environment.name": "", "deployment.environment": "staging"},
			want:      "staging",
			wantFound: true,
		},
		{
			name:      "OldOnSpan_CurrentOnResourceWins",
			names:     []string{"service.peer.name", "peer.service"},
			span:      map[string]any{"peer.service": "ledger-old"},
			resource:  map[string]any{"service.peer.name": "ledger"},
			want:      "ledger",
			wantFound: true,
		},
		{
			name:      "EmptyOnSpan_SameNameOnResource_SpanWins",
			names:     []string{"k8s.cluster.name"},
			span:      map[string]any{"k8s.cluster.name": ""},
			resource:  map[string]any{"k8s.cluster.name": "eu-west"},
			want:      "",
			wantFound: true,
		},
		{
			name:      "OnlyEmptyValues_FirstEmpty",
			names:     []string{"rpc.system.name", "rpc.system"},
			span:      map[string]any{"rpc.system": ""},
			want:      "",
			wantFound: true,
		},
		{
			name:      "ZeroNumber_NotEmpty",
			names:     []string{"http.response.status_code", "http.status_code"},
			span:      map[string]any{"http.response.status_code": int64(0), "http.status_code": int64(503)},
			want:      int64(0),
			wantFound: true,
		},
		{
			name:      "NoName_NotFound",
			names:     []string{"url.full", "http.url"},
			span:      map[string]any{"url.path": "/cart"},
			wantFound: false,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			span := pcommon.NewMap()
			require.NoError(t, span.FromRaw(testCase.span))
			resource := pcommon.NewMap()
			require.NoError(t, resource.FromRaw(testCase.resource))

			value, found := Value(testCase.names, span, resource)

			require.Equal(t, testCase.wantFound, found)
			if found {
				assert.Equal(t, testCase.want, value.AsRaw())
			}
		})
	}
}
