package fieldvalues

import (
	"go.opentelemetry.io/collector/pdata/ptrace"

	tracesschema "github.com/SigNoz/signoz-otel-collector/pkg/schema/traces"
)

// spanKeys are the fields that every span has.
var spanKeys = [...]fieldKey{
	{ctx: contextSpan, dataType: typeString, name: "name"},
	{ctx: contextSpan, dataType: typeString, name: "kind_string"},
	{ctx: contextSpan, dataType: typeInt64, name: "kind"},
	{ctx: contextSpan, dataType: typeString, name: "status_code_string"},
	{ctx: contextSpan, dataType: typeInt64, name: "status_code"},
	{ctx: contextSpan, dataType: typeBool, name: "has_error"},
	{ctx: contextSpan, dataType: typeString, name: "is_remote"},
}

func appendTraceKeys(dst []fieldKey, td ptrace.Traces) []fieldKey {
	if td.SpanCount() > 0 {
		dst = append(dst, spanKeys[:]...)
	}
	rss := td.ResourceSpans()
	for i := 0; i < rss.Len(); i++ {
		rs := rss.At(i)
		dst = appendAttrKeys(dst, contextResource, rs.Resource().Attributes(), false, true)
		sss := rs.ScopeSpans()
		for j := 0; j < sss.Len(); j++ {
			ss := sss.At(j)
			if ss.Scope().Name() != "" {
				dst = append(dst, fieldKey{ctx: contextScope, dataType: typeString, name: "scope.name"})
			}
			if ss.Scope().Version() != "" {
				dst = append(dst, fieldKey{ctx: contextScope, dataType: typeString, name: "scope.version"})
			}
			dst = appendAttrKeys(dst, contextScope, ss.Scope().Attributes(), false, false)
			spans := ss.Spans()
			for k := 0; k < spans.Len(); k++ {
				span := spans.At(k)
				dst = appendCalculatedKeys(dst, span)
				dst = appendAttrKeys(dst, contextAttribute, span.Attributes(), false, true)
				events := span.Events()
				for e := 0; e < events.Len(); e++ {
					dst = append(dst, fieldKey{ctx: contextEvent, dataType: typeString, name: "name"})
					dst = appendAttrKeys(dst, contextEvent, events.At(e).Attributes(), false, false)
				}
			}
		}
	}
	return dst
}

// appendCalculatedKeys adds the span fields that the traces exporter derives
// from attributes and flags. A span has the key only when it has a value for
// the field.
func appendCalculatedKeys(dst []fieldKey, span ptrace.Span) []fieldKey {
	c := tracesschema.NewCalculatedColumns(span)
	for _, f := range [...]struct{ name, value string }{
		{"http_method", c.HTTPMethod},
		{"http_host", c.HTTPHost},
		{"http_url", c.HTTPURL},
		{"response_status_code", c.ResponseStatusCode},
		{"db_name", c.DBName},
		{"db_operation", c.DBOperation},
		{"external_http_method", c.ExternalHTTPMethod},
		{"external_http_url", c.ExternalHTTPURL},
	} {
		if f.value != "" {
			dst = append(dst, fieldKey{ctx: contextSpan, dataType: typeString, name: f.name})
		}
	}
	return dst
}
