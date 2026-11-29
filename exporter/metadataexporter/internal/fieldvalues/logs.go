package fieldvalues

import (
	"go.opentelemetry.io/collector/pdata/plog"

	"github.com/SigNoz/signoz-otel-collector/constants"
)

func appendLogKeys(dst []fieldKey, ld plog.Logs, body *BodyJSONLimits) []fieldKey {
	rls := ld.ResourceLogs()
	for i := 0; i < rls.Len(); i++ {
		rl := rls.At(i)
		dst = appendAttrKeys(dst, contextResource, rl.Resource().Attributes(), "", false)
		sls := rl.ScopeLogs()
		for j := 0; j < sls.Len(); j++ {
			sl := sls.At(j)
			if sl.Scope().Name() != "" {
				dst = append(dst, fieldKey{ctx: contextScope, dataType: typeString, name: "scope_name"})
			}
			if sl.Scope().Version() != "" {
				dst = append(dst, fieldKey{ctx: contextScope, dataType: typeString, name: "scope_version"})
			}
			dst = appendAttrKeys(dst, contextScope, sl.Scope().Attributes(), "", false)
			lrs := sl.LogRecords()
			for k := 0; k < lrs.Len(); k++ {
				lr := lrs.At(k)
				if lr.SeverityText() != "" {
					dst = append(dst, fieldKey{ctx: contextLog, dataType: typeString, name: "severity_text"})
				}
				if lr.SeverityNumber() != plog.SeverityNumberUnspecified {
					dst = append(dst, fieldKey{ctx: contextLog, dataType: typeInt64, name: "severity_number"})
				}
				dst = appendAttrKeys(dst, contextAttribute, lr.Attributes(), constants.OriginalBodyAttributeKey, false)
				if body != nil {
					dst = appendBodyKeys(dst, lr.Body(), *body)
				}
			}
		}
	}
	return dst
}
