package fieldvalues

import "go.opentelemetry.io/collector/pdata/plog"

func (p *push) addLogs(rl plog.ResourceLogs) {
	resource := p.addResource(rl.Resource().Attributes(), false)
	sls := rl.ScopeLogs()
	for j := 0; j < sls.Len(); j++ {
		sl := sls.At(j)
		p.pairs = p.pairs[:0]
		if name := sl.Scope().Name(); name != "" {
			p.addString(contextScope, typeString, "scope_name", name)
		}
		if version := sl.Scope().Version(); version != "" {
			p.addString(contextScope, typeString, "scope_version", version)
		}
		p.addAttrs(contextScope, sl.Scope().Attributes(), false, false)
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
			p.addAttrs(contextAttribute, lr.Attributes(), true, false)
			if p.w.bodyJSON != nil {
				p.addBody(lr.Body())
			}
			if p.values {
				p.addRecord(resource, p.pairs, nil)
				p.flushIfFull()
			}
		}
	}
}
