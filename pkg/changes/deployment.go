package changes

import (
	"strings"

	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pipeline"

	"github.com/SigNoz/signoz-otel-collector/internal/common/semconvfamilies"
)

const (
	serviceNameAttribute     = "service.name"
	environmentAttribute     = "deployment.environment.name"
	unknownServiceNamePrefix = "unknown_service"
)

type Deployment struct {
	Service          string
	Environment      string
	Version          string
	ServiceAttribute string
	VersionAttribute string
}

type versionRule struct {
	versionAttribute string
	// serviceAttributes are tried in order when service.name is not set.
	serviceAttributes []string
	metricsOnly       bool
}

var versionRules = []versionRule{
	{versionAttribute: "service.version"},
	{versionAttribute: "aws.ecs.task.revision", serviceAttributes: []string{"aws.ecs.task.family", "aws.ecs.service.name"}},
	{versionAttribute: "faas.version", serviceAttributes: []string{"faas.name"}},
	{versionAttribute: "redis.version", serviceAttributes: []string{"server.address"}, metricsOnly: true},
	{versionAttribute: "elasticsearch.node.version", serviceAttributes: []string{"elasticsearch.cluster.name"}, metricsOnly: true},
	{versionAttribute: "oracle.db.version", serviceAttributes: []string{"oracledb.instance.name"}, metricsOnly: true},
	{versionAttribute: "db.system.version", serviceAttributes: []string{"server.address"}, metricsOnly: true},
}

// ResolveDeployment uses the first version attribute that is set, and reports false when it has no service name.
func ResolveDeployment(resource pcommon.Map, signal pipeline.Signal) (Deployment, bool) {
	for _, rule := range versionRules {
		if rule.metricsOnly && signal != pipeline.SignalMetrics {
			continue
		}
		version := readString(resource, rule.versionAttribute)
		if version == "" {
			continue
		}
		service, serviceAttribute := resolveService(resource, rule.serviceAttributes)
		if service == "" {
			return Deployment{}, false
		}
		environment := ""
		if value, ok := semconvfamilies.Value(semconvfamilies.Members(environmentAttribute), resource); ok {
			environment = value.AsString()
		}
		return Deployment{
			Service:          service,
			Environment:      environment,
			Version:          version,
			ServiceAttribute: serviceAttribute,
			VersionAttribute: rule.versionAttribute,
		}, true
	}
	return Deployment{}, false
}

func resolveService(resource pcommon.Map, fallbackAttributes []string) (string, string) {
	if service := readString(resource, serviceNameAttribute); service != "" && !strings.HasPrefix(service, unknownServiceNamePrefix) {
		return service, serviceNameAttribute
	}
	for _, attribute := range fallbackAttributes {
		if service := readString(resource, attribute); service != "" {
			return service, attribute
		}
	}
	return "", ""
}

func readString(attributes pcommon.Map, name string) string {
	value, ok := attributes.Get(name)
	if !ok {
		return ""
	}
	return value.AsString()
}
