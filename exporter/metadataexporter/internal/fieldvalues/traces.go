package fieldvalues

import (
	"go.opentelemetry.io/collector/pdata/ptrace"

	tracesschema "github.com/SigNoz/signoz-otel-collector/pkg/schema/traces"
)

// The flags of a span say whether its parent is remote, as the traces
// exporter reads them.
const (
	hasIsRemoteMask uint32 = 0x00000100
	isRemoteMask    uint32 = 0x00000200
)

func (p *push) addSpans(rs ptrace.ResourceSpans) {
	resource := p.addResource(rs.Resource().Attributes(), true)
	sss := rs.ScopeSpans()
	for j := 0; j < sss.Len(); j++ {
		ss := sss.At(j)
		p.pairs = p.pairs[:0]
		// The traces exporter stores the name and the version of a scope as
		// scope attributes, and an attribute of the scope with the same
		// name takes their place.
		scopeAttrs := ss.Scope().Attributes()
		if _, replaced := scopeAttrs.Get("scope.name"); !replaced && ss.Scope().Name() != "" {
			p.addString(contextScope, typeString, "scope.name", ss.Scope().Name())
		}
		if _, replaced := scopeAttrs.Get("scope.version"); !replaced && ss.Scope().Version() != "" {
			p.addString(contextScope, typeString, "scope.version", ss.Scope().Version())
		}
		p.addAttrs(contextScope, scopeAttrs, false, false)
		scope := len(p.pairs)
		spans := ss.Spans()
		for k := 0; k < spans.Len(); k++ {
			span := spans.At(k)
			p.pairs = p.pairs[:scope]
			p.addString(contextSpan, typeString, "name", span.Name())
			p.addString(contextSpan, typeString, "kind_string", span.Kind().String())
			p.addNumber(contextSpan, typeInt64, "kind", float64(span.Kind()))
			p.addString(contextSpan, typeString, "status_code_string", span.Status().Code().String())
			p.addNumber(contextSpan, typeInt64, "status_code", float64(span.Status().Code()))
			p.addCalculated(span)
			p.addAttrs(contextAttribute, span.Attributes(), false, true)
			fields := len(p.pairs)
			events := span.Events()
			for e := 0; e < events.Len(); e++ {
				p.addString(contextEvent, typeString, "name", events.At(e).Name())
				p.addAttrs(contextEvent, events.At(e).Attributes(), false, false)
			}
			if p.values {
				p.addRecord(resource, p.pairs[:fields], p.pairs[fields:])
				p.flushIfFull()
			}
		}
	}
}

// addCalculated adds the span fields that the traces exporter derives from
// attributes and flags. Apart from is_remote and has_error, a span has the
// field only when it has a value for it.
func (p *push) addCalculated(span ptrace.Span) {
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
			p.addString(contextSpan, typeString, f.name, f.value)
		}
	}
	isRemote := "unknown"
	if flags := span.Flags(); flags&hasIsRemoteMask != 0 {
		isRemote = "no"
		if flags&isRemoteMask != 0 {
			isRemote = "yes"
		}
	}
	p.addString(contextSpan, typeString, "is_remote", isRemote)
	p.addBool(contextSpan, typeBool, "has_error", c.HasError)
}
