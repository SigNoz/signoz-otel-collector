package changes

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pipeline"
)

func TestResolveDeployment(t *testing.T) {
	testCases := []struct {
		name     string
		resource map[string]any
		signal   pipeline.Signal
		expected Deployment
		found    bool
	}{
		{
			name:     "ServiceVersion_ServiceName",
			resource: map[string]any{"service.name": "checkout", "service.version": "1.4.2", "deployment.environment.name": "prod"},
			signal:   pipeline.SignalTraces,
			expected: Deployment{Service: "checkout", Environment: "prod", Version: "1.4.2", ServiceAttribute: "service.name", VersionAttribute: "service.version"},
			found:    true,
		},
		{
			name:     "ServiceVersion_OldEnvironmentName",
			resource: map[string]any{"service.name": "cart", "service.version": "v9", "deployment.environment": "staging"},
			signal:   pipeline.SignalLogs,
			expected: Deployment{Service: "cart", Environment: "staging", Version: "v9", ServiceAttribute: "service.name", VersionAttribute: "service.version"},
			found:    true,
		},
		{
			name:     "ServiceVersion_NoEnvironment_EmptyEnvironment",
			resource: map[string]any{"service.name": "ledger", "service.version": "2026.12.1"},
			signal:   pipeline.SignalMetrics,
			expected: Deployment{Service: "ledger", Version: "2026.12.1", ServiceAttribute: "service.name", VersionAttribute: "service.version"},
			found:    true,
		},
		{
			name:     "ServiceVersion_WinsOverLaterRows",
			resource: map[string]any{"service.name": "api", "service.version": "3.0.0", "aws.ecs.task.revision": "41", "faas.version": "12"},
			signal:   pipeline.SignalTraces,
			expected: Deployment{Service: "api", Version: "3.0.0", ServiceAttribute: "service.name", VersionAttribute: "service.version"},
			found:    true,
		},
		{
			name:     "EcsTaskRevision_ServiceNameSet_ServiceNameUsed",
			resource: map[string]any{"service.name": "orders", "aws.ecs.task.revision": "17", "aws.ecs.task.family": "orders-task"},
			signal:   pipeline.SignalTraces,
			expected: Deployment{Service: "orders", Version: "17", ServiceAttribute: "service.name", VersionAttribute: "aws.ecs.task.revision"},
			found:    true,
		},
		{
			name:     "EcsTaskRevision_NoServiceName_TaskFamilyUsed",
			resource: map[string]any{"aws.ecs.task.revision": "8", "aws.ecs.task.family": "billing-task", "aws.ecs.service.name": "billing-svc"},
			signal:   pipeline.SignalLogs,
			expected: Deployment{Service: "billing-task", Version: "8", ServiceAttribute: "aws.ecs.task.family", VersionAttribute: "aws.ecs.task.revision"},
			found:    true,
		},
		{
			name:     "EcsTaskRevision_NoTaskFamily_EcsServiceNameUsed",
			resource: map[string]any{"aws.ecs.task.revision": "23", "aws.ecs.service.name": "search-svc"},
			signal:   pipeline.SignalMetrics,
			expected: Deployment{Service: "search-svc", Version: "23", ServiceAttribute: "aws.ecs.service.name", VersionAttribute: "aws.ecs.task.revision"},
			found:    true,
		},
		{
			name:     "EcsTaskRevision_IntValue_ConvertedToString",
			resource: map[string]any{"aws.ecs.task.revision": int64(7), "aws.ecs.task.family": "mailer"},
			signal:   pipeline.SignalTraces,
			expected: Deployment{Service: "mailer", Version: "7", ServiceAttribute: "aws.ecs.task.family", VersionAttribute: "aws.ecs.task.revision"},
			found:    true,
		},
		{
			name:     "FaasVersion_UnknownServiceName_FaasNameUsed",
			resource: map[string]any{"service.name": "unknown_service:node", "faas.version": "5", "faas.name": "resize-image"},
			signal:   pipeline.SignalTraces,
			expected: Deployment{Service: "resize-image", Version: "5", ServiceAttribute: "faas.name", VersionAttribute: "faas.version"},
			found:    true,
		},
		{
			name:     "RedisVersion_Metrics_ServerAddressUsed",
			resource: map[string]any{"redis.version": "7.2.4", "server.address": "redis-0.cache"},
			signal:   pipeline.SignalMetrics,
			expected: Deployment{Service: "redis-0.cache", Version: "7.2.4", ServiceAttribute: "server.address", VersionAttribute: "redis.version"},
			found:    true,
		},
		{
			name:     "ElasticsearchNodeVersion_Metrics_ClusterNameUsed",
			resource: map[string]any{"elasticsearch.node.version": "8.15.0", "elasticsearch.cluster.name": "logs-es"},
			signal:   pipeline.SignalMetrics,
			expected: Deployment{Service: "logs-es", Version: "8.15.0", ServiceAttribute: "elasticsearch.cluster.name", VersionAttribute: "elasticsearch.node.version"},
			found:    true,
		},
		{
			name:     "OracleDbVersion_Metrics_InstanceNameUsed",
			resource: map[string]any{"oracle.db.version": "19c", "oracledb.instance.name": "ORCL1"},
			signal:   pipeline.SignalMetrics,
			expected: Deployment{Service: "ORCL1", Version: "19c", ServiceAttribute: "oracledb.instance.name", VersionAttribute: "oracle.db.version"},
			found:    true,
		},
		{
			name:     "DbSystemVersion_Metrics_ServiceNameSet_ServiceNameUsed",
			resource: map[string]any{"service.name": "pg-main", "db.system.version": "16.3", "server.address": "10.0.0.4"},
			signal:   pipeline.SignalMetrics,
			expected: Deployment{Service: "pg-main", Version: "16.3", ServiceAttribute: "service.name", VersionAttribute: "db.system.version"},
			found:    true,
		},
		{
			name:     "RedisVersion_Traces_NotFound",
			resource: map[string]any{"service.name": "cache-client", "redis.version": "7.0.1"},
			signal:   pipeline.SignalTraces,
		},
		{
			name:     "DbSystemVersion_Logs_NotFound",
			resource: map[string]any{"db.system.version": "15.1", "server.address": "db.internal"},
			signal:   pipeline.SignalLogs,
		},
		{
			name:     "EmptyServiceVersion_NextRowUsed",
			resource: map[string]any{"service.name": "gateway", "service.version": "", "faas.version": "2"},
			signal:   pipeline.SignalTraces,
			expected: Deployment{Service: "gateway", Version: "2", ServiceAttribute: "service.name", VersionAttribute: "faas.version"},
			found:    true,
		},
		{
			name:     "ServiceVersion_NoServiceName_NotFound",
			resource: map[string]any{"service.version": "1.0.0"},
			signal:   pipeline.SignalTraces,
		},
		{
			name:     "ServiceVersion_UnknownServiceName_NotFound",
			resource: map[string]any{"service.name": "unknown_service", "service.version": "0.3.1"},
			signal:   pipeline.SignalLogs,
		},
		{
			name:     "NoVersion_NotFound",
			resource: map[string]any{"service.name": "frontend", "deployment.environment.name": "dev"},
			signal:   pipeline.SignalMetrics,
		},
		{
			name:     "EmptyResource_NotFound",
			resource: map[string]any{},
			signal:   pipeline.SignalTraces,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			resource := pcommon.NewMap()
			require.NoError(t, resource.FromRaw(testCase.resource))

			deployment, found := ResolveDeployment(resource, testCase.signal)

			assert.Equal(t, testCase.found, found)
			assert.Equal(t, testCase.expected, deployment)
		})
	}
}

func BenchmarkResolveDeployment(b *testing.B) {
	resource := pcommon.NewMap()
	require.NoError(b, resource.FromRaw(map[string]any{
		"service.name": "checkout", "service.version": "1.4.2", "deployment.environment.name": "prod",
		"k8s.namespace.name": "shop", "k8s.pod.name": "checkout-7d9f", "k8s.cluster.name": "prod-1", "host.name": "node-3",
	}))
	b.ReportAllocs()
	for b.Loop() {
		ResolveDeployment(resource, pipeline.SignalTraces)
	}
}
