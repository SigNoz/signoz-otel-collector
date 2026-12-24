package changes

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/pdata/pcommon"
)

func TestNewLabelKeys(t *testing.T) {
	testCases := []struct {
		name              string
		resourceLabelKeys []string
		expected          LabelKeys
	}{
		{
			name:     "NoResourceLabelKeys_IdentityKeysSorted",
			expected: LabelKeys{"deployment.environment.name", "service.name", "service.version"},
		},
		{
			name:              "ResourceLabelKeys_SortedWithIdentityKeys",
			resourceLabelKeys: []string{"k8s.namespace.name", "cloud.region"},
			expected:          LabelKeys{"cloud.region", "deployment.environment.name", "k8s.namespace.name", "service.name", "service.version"},
		},
		{
			name:              "RepeatedAndIdentityKeys_Deduplicated",
			resourceLabelKeys: []string{"service.name", "k8s.cluster.name", "k8s.cluster.name"},
			expected:          LabelKeys{"deployment.environment.name", "k8s.cluster.name", "service.name", "service.version"},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			assert.Equal(t, testCase.expected, NewLabelKeys(testCase.resourceLabelKeys))
		})
	}
}

func TestBuildLabels(t *testing.T) {
	testCases := []struct {
		name       string
		resource   map[string]any
		deployment Deployment
		expected   [][2]string
	}{
		{
			name:       "IdentityOnly_SortedKeys",
			resource:   map[string]any{"service.name": "checkout", "service.version": "1.4.2", "deployment.environment.name": "prod"},
			deployment: Deployment{Service: "checkout", Environment: "prod", Version: "1.4.2"},
			expected:   [][2]string{{"deployment.environment.name", "prod"}, {"service.name", "checkout"}, {"service.version", "1.4.2"}},
		},
		{
			name:       "EmptyEnvironment_KeyLeftOut",
			resource:   map[string]any{"service.name": "ledger", "service.version": "v7"},
			deployment: Deployment{Service: "ledger", Version: "v7"},
			expected:   [][2]string{{"service.name", "ledger"}, {"service.version", "v7"}},
		},
		{
			name:       "FallbackAttributes_WrittenUnderIdentityKeys",
			resource:   map[string]any{"aws.ecs.task.family": "billing-task", "aws.ecs.task.revision": "8", "deployment.environment": "staging", "aws.ecs.cluster.arn": "arn:aws:ecs:eu-west-1:1:cluster/main"},
			deployment: Deployment{Service: "billing-task", Environment: "staging", Version: "8"},
			expected:   [][2]string{{"aws.ecs.cluster.arn", "arn:aws:ecs:eu-west-1:1:cluster/main"}, {"deployment.environment.name", "staging"}, {"service.name", "billing-task"}, {"service.version", "8"}},
		},
		{
			name:       "UnknownServiceName_ResolvedServiceWritten",
			resource:   map[string]any{"service.name": "unknown_service:java", "faas.name": "resize-image", "faas.version": "5"},
			deployment: Deployment{Service: "resize-image", Version: "5"},
			expected:   [][2]string{{"service.name", "resize-image"}, {"service.version", "5"}},
		},
		{
			name:       "AllowedResourceLabels_Copied_OthersDropped",
			resource:   map[string]any{"service.name": "cart", "service.version": "2.0.1", "k8s.namespace.name": "shop", "k8s.cluster.name": "prod-eu-1", "k8s.pod.name": "cart-6c7d", "host.name": "node-9", "cloud.region": "eu-west-1"},
			deployment: Deployment{Service: "cart", Version: "2.0.1"},
			expected:   [][2]string{{"cloud.region", "eu-west-1"}, {"k8s.cluster.name", "prod-eu-1"}, {"k8s.namespace.name", "shop"}, {"service.name", "cart"}, {"service.version", "2.0.1"}},
		},
		{
			name:       "EmptyResourceLabel_KeyLeftOut",
			resource:   map[string]any{"service.name": "search", "service.version": "11", "service.namespace": "", "cloud.provider": "gcp"},
			deployment: Deployment{Service: "search", Version: "11"},
			expected:   [][2]string{{"cloud.provider", "gcp"}, {"service.name", "search"}, {"service.version", "11"}},
		},
	}

	keys := NewLabelKeys(DefaultResourceLabelKeys)
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			resource := pcommon.NewMap()
			require.NoError(t, resource.FromRaw(testCase.resource))

			labels := BuildLabels(resource, testCase.deployment, keys)

			var pairs [][2]string
			for key, value := range labels.Values.All {
				pairs = append(pairs, [2]string{key, value})
			}
			assert.Equal(t, testCase.expected, pairs)
		})
	}
}

func TestBuildLabelsHash(t *testing.T) {
	keys := NewLabelKeys(DefaultResourceLabelKeys)
	build := func(t *testing.T, raw map[string]any, deployment Deployment) Labels {
		resource := pcommon.NewMap()
		require.NoError(t, resource.FromRaw(raw))
		return BuildLabels(resource, deployment, keys)
	}

	testCases := []struct {
		name       string
		resource   map[string]any
		deployment Deployment
		other      map[string]any
		otherDep   Deployment
		equal      bool
	}{
		{
			name:       "LabelsOutsideAllowedListDiffer_SameHash",
			resource:   map[string]any{"k8s.namespace.name": "shop", "k8s.pod.name": "api-1"},
			deployment: Deployment{Service: "api", Version: "3.1.0"},
			other:      map[string]any{"k8s.namespace.name": "shop", "k8s.pod.name": "api-2", "host.name": "node-4"},
			otherDep:   Deployment{Service: "api", Version: "3.1.0"},
			equal:      true,
		},
		{
			name:       "VersionDiffers_DifferentHash",
			resource:   map[string]any{"k8s.namespace.name": "pay"},
			deployment: Deployment{Service: "payments", Version: "9.0.0"},
			other:      map[string]any{"k8s.namespace.name": "pay"},
			otherDep:   Deployment{Service: "payments", Version: "9.0.1"},
		},
		{
			name:       "AllowedLabelDiffers_DifferentHash",
			resource:   map[string]any{"k8s.cluster.name": "prod-us-1"},
			deployment: Deployment{Service: "mailer", Version: "44"},
			other:      map[string]any{"k8s.cluster.name": "prod-us-2"},
			otherDep:   Deployment{Service: "mailer", Version: "44"},
		},
		{
			name:       "ValueMovesBetweenKeys_DifferentHash",
			resource:   map[string]any{"cloud.platform": "gcp"},
			deployment: Deployment{Service: "auth", Version: "5"},
			other:      map[string]any{"cloud.provider": "gcp"},
			otherDep:   Deployment{Service: "auth", Version: "5"},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			first := build(t, testCase.resource, testCase.deployment)
			second := build(t, testCase.other, testCase.otherDep)
			if testCase.equal {
				assert.Equal(t, first.Hash, second.Hash)
				return
			}
			assert.NotEqual(t, first.Hash, second.Hash)
		})
	}
}

func BenchmarkBuildLabels(b *testing.B) {
	resource := pcommon.NewMap()
	require.NoError(b, resource.FromRaw(map[string]any{
		"service.name": "checkout", "service.version": "1.4.2", "deployment.environment.name": "prod",
		"k8s.namespace.name": "shop", "k8s.pod.name": "checkout-7d9f", "k8s.cluster.name": "prod-1", "k8s.deployment.name": "checkout", "host.name": "node-3",
	}))
	deployment := Deployment{Service: "checkout", Environment: "prod", Version: "1.4.2"}
	keys := NewLabelKeys(DefaultResourceLabelKeys)
	b.ReportAllocs()
	for b.Loop() {
		BuildLabels(resource, deployment, keys)
	}
}
