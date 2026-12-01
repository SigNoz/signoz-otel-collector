package common

import (
	"go.opentelemetry.io/collector/pdata/pcommon"
	semconv "go.opentelemetry.io/otel/semconv/v1.5.0"
)

func ServiceName(input pcommon.Resource) string {
	service, found := input.Attributes().Get(string(semconv.ServiceNameKey))
	if !found {
		return "<nil-service-name>"
	}

	return service.Str()
}
