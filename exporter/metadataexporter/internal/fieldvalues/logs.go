package fieldvalues

import "go.opentelemetry.io/collector/pdata/plog"

// logsScopeNames are the names for which a read of logs gives the name or
// the version of a scope.
var logsScopeNames = []string{"name", "scope.name", "scope_name", "version", "scope.version", "scope_version"}

func (p *push) addLogs(rl plog.ResourceLogs) {
	p.seeResourceKeys(rl.Resource().Attributes(), false)
	resource := p.addResource(rl.Resource().Attributes(), false)
	sls := rl.ScopeLogs()
	for j := 0; j < sls.Len(); j++ {
		sl := sls.At(j)
		p.addScope(sl.Scope(), "scope_name", "scope_version", logsScopeNames)
		scope := len(p.pairs)
		lrs := sl.LogRecords()
		for k := 0; k < lrs.Len(); k++ {
			lr := lrs.At(k)
			p.pairs = p.pairs[:scope]
			if lr.SeverityText() != "" {
				p.addString(contextLog, typeString, "severity_text", lr.SeverityText())
			}
			if lr.SeverityNumber() != plog.SeverityNumberUnspecified {
				p.addNumber(contextLog, typeInt64, "severity_number", float64(lr.SeverityNumber()))
			}
			if lr.EventName() != "" {
				p.addString(contextLog, typeString, "event_name", lr.EventName())
			}
			p.addAttrs(contextAttribute, lr.Attributes(), true, false)
			if p.w.bodyJSON != nil {
				p.addBody(lr.Body())
			}
			if p.values {
				p.addRecord(resource, resource, p.pairs, nil)
				p.flushIfFull()
			}
		}
	}
}
