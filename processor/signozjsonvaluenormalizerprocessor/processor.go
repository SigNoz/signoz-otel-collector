package signozjsonvaluenormalizerprocessor

import (
	"context"
	"slices"

	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/ptrace"

	"github.com/SigNoz/signoz-otel-collector/utils"
)

type logsProcessor struct {
	body       bool
	attributes bool
}

func newLogsProcessor(cfg SignalConfig) *logsProcessor {
	return &logsProcessor{
		body:       slices.Contains(cfg.Fields, FieldBody),
		attributes: slices.Contains(cfg.Fields, FieldAttributes),
	}
}

func (p *logsProcessor) processLogs(_ context.Context, ld plog.Logs) (plog.Logs, error) {
	rls := ld.ResourceLogs()
	for i := 0; i < rls.Len(); i++ {
		sls := rls.At(i).ScopeLogs()
		for j := 0; j < sls.Len(); j++ {
			lrs := sls.At(j).LogRecords()
			for k := 0; k < lrs.Len(); k++ {
				lr := lrs.At(k)
				if p.body {
					utils.SanitizeValue(lr.Body())
				}
				if p.attributes {
					utils.SanitizeMap(lr.Attributes())
				}
			}
		}
	}
	return ld, nil
}

type tracesProcessor struct {
	attributes bool
	scope      bool
}

func newTracesProcessor(cfg SignalConfig) *tracesProcessor {
	return &tracesProcessor{
		attributes: slices.Contains(cfg.Fields, FieldAttributes),
		scope:      slices.Contains(cfg.Fields, FieldScope),
	}
}

func (p *tracesProcessor) processTraces(_ context.Context, td ptrace.Traces) (ptrace.Traces, error) {
	rss := td.ResourceSpans()
	for i := 0; i < rss.Len(); i++ {
		sss := rss.At(i).ScopeSpans()
		for j := 0; j < sss.Len(); j++ {
			ss := sss.At(j)
			if p.scope {
				utils.SanitizeMap(ss.Scope().Attributes())
			}
			if !p.attributes {
				continue
			}
			spans := ss.Spans()
			for k := 0; k < spans.Len(); k++ {
				utils.SanitizeMap(spans.At(k).Attributes())
			}
		}
	}
	return td, nil
}
