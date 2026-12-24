package changes

import (
	"slices"

	"github.com/ClickHouse/clickhouse-go/v2/lib/column/orderedmap"
	"github.com/cespare/xxhash/v2"
	"go.opentelemetry.io/collector/pdata/pcommon"
)

const serviceVersionAttribute = "service.version"

var labelSeparator = []byte{0}

var identityLabelKeys = []string{serviceNameAttribute, environmentAttribute, serviceVersionAttribute}

var DefaultResourceLabelKeys = []string{
	"k8s.cluster.name",
	"k8s.namespace.name",
	"k8s.deployment.name",
	"k8s.statefulset.name",
	"k8s.daemonset.name",
	"k8s.cronjob.name",
	"service.namespace",
	"cloud.provider",
	"cloud.platform",
	"cloud.region",
	"cloud.account.id",
	"aws.ecs.cluster.arn",
}

// LabelKeys is sorted: rows merge in ClickHouse only when their label keys are in the same order.
type LabelKeys []string

func NewLabelKeys(resourceLabelKeys []string) LabelKeys {
	keys := slices.Concat(identityLabelKeys, resourceLabelKeys)
	slices.Sort(keys)
	return slices.Compact(keys)
}

type Labels struct {
	Values *orderedmap.Map[string, string]
	Hash   uint64
}

func BuildLabels(resource pcommon.Map, deployment Deployment, keys LabelKeys) Labels {
	values := make(orderedmap.Map[string, string], 0, len(keys))
	for _, key := range keys {
		if value := readLabel(resource, deployment, key); value != "" {
			values.Put(key, value)
		}
	}
	return Labels{Values: &values, Hash: HashLabels(resource, deployment, keys)}
}

// HashLabels is the hash BuildLabels gives, without building the labels.
func HashLabels(resource pcommon.Map, deployment Deployment, keys LabelKeys) uint64 {
	var digest xxhash.Digest
	digest.Reset()
	for _, key := range keys {
		value := readLabel(resource, deployment, key)
		if value == "" {
			continue
		}
		_, _ = digest.WriteString(key)
		_, _ = digest.Write(labelSeparator)
		_, _ = digest.WriteString(value)
		_, _ = digest.Write(labelSeparator)
	}
	return digest.Sum64()
}

func readLabel(resource pcommon.Map, deployment Deployment, key string) string {
	switch key {
	case serviceNameAttribute:
		return deployment.Service
	case environmentAttribute:
		return deployment.Environment
	case serviceVersionAttribute:
		return deployment.Version
	default:
		return readString(resource, key)
	}
}
