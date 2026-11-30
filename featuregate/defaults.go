package featuregate

import (
	"go.opentelemetry.io/collector/featuregate"
)

// DisabledByDefault can be overridden with --feature-gates.
var DisabledByDefault = []string{
	"connector.spanmetrics.includeCollectorInstanceID",
	"datadog.EnableScopeConvention",
	"exporter.datadogexporter.AddUnits",
	"exporter.datadogexporter.DisableAllMetricRemapping",
	"exporter.datadogexporter.metricremappingdisabled",
	"exporter.prometheus.DisableResourceToTelemetryConversion",
	"extension.encoding.googlecloudlogentryencoding.DontEmitV0RPCConventions",
	"filelog.allowFileDeletion",
	"filelog.mtimeSortType",
	"filelog.windows.caseInsensitive",
	"pkg.ottl.functions.enableDynamicSliceArguments",
	"pkg.stanza.addDefaultScopeName",
	"pkg.translator.azurelogs.DontEmitV0LogConventions",
	"pkg.translator.azurelogs.EmitV1LogConventions",
	"pkg.translator.jaeger.DontEmitV0HttpConventions",
	"pkg.translator.jaeger.EmitV1HttpConventions",
	"pkg.translator.zipkin.DontEmitV0CloudResourceConventions",
	"pkg.translator.zipkin.DontEmitV0HttpConventions",
	"pkg.translator.zipkin.DontEmitV0ScopeConventions",
	"pkg.translator.zipkin.EmitV1CloudResourceConventions",
	"pkg.translator.zipkin.EmitV1HttpConventions",
	"pkg.translator.zipkin.EmitV1ScopeConventions",
	"processor.k8sattributes.DontEmitV0K8sConventions",
	"processor.k8sattributes.EmitV1K8sConventions",
	"processor.k8sattributes.telemetry.disableOldFormatMetrics",
	"processor.k8sattributes.telemetry.enableNewFormatMetrics",
	"processor.transform.enableProfiles",
	"receiver.awsxray.DontEmitV0HttpConventions",
	"receiver.awsxray.EmitV1HttpConventions",
	"receiver.datadogreceiver.Enable128BitTraceID",
	"receiver.githubreceiver.UseCheckRunID",
	"receiver.hostmetricsreceiver.UseLinuxMemAvailable",
	"receiver.kubeletstats.cpuUsageScrapeBased",
	"receiver.vcenter.resourcePoolMemoryUsageAttribute",
	"service.partialReloadReceivers",
}

// ApplyDefaults must run before --feature-gates is parsed. It returns the IDs
// it could not disable: unregistered, or no longer beta.
func ApplyDefaults(reg *featuregate.Registry) []string {
	beta := map[string]bool{}
	reg.VisitAll(func(g *featuregate.Gate) {
		beta[g.ID()] = g.Stage() == featuregate.StageBeta
	})

	var skipped []string
	for _, id := range DisabledByDefault {
		if !beta[id] {
			skipped = append(skipped, id)
			continue
		}
		_ = reg.Set(id, false)
	}
	return skipped
}
