// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package signozsignaltometricsconnector

import (
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/ptrace"

	"github.com/SigNoz/signoz-otel-collector/connectors/signozsignaltometricsconnector/program"
	tracesschema "github.com/SigNoz/signoz-otel-collector/pkg/schema/traces"
	"github.com/SigNoz/signoz-otel-collector/utils"
)

// buildSpanEnv takes the resource's attributes already converted, so
// one conversion serves every span of the resource.
func buildSpanEnv(rawSpanResourceAttributes map[string]any, span ptrace.Span) program.Span {
	columns := tracesschema.NewCalculatedColumns(span)

	return program.Span{
		Name:             span.Name(),
		KindString:       span.Kind().String(),
		DurationNano:     uint64(span.EndTimestamp() - span.StartTimestamp()),
		StatusCodeString: span.Status().Code().String(),
		TraceID:          utils.TraceIDToHexOrEmptyString(span.TraceID()),
		SpanID:           utils.SpanIDToHexOrEmptyString(span.SpanID()),
		ParentSpanID:     utils.SpanIDToHexOrEmptyString(span.ParentSpanID()),
		TraceState:       span.TraceState().AsRaw(),

		HasError:           columns.HasError,
		ResponseStatusCode: columns.ResponseStatusCode,
		HTTPURL:            columns.HTTPURL,
		HTTPMethod:         columns.HTTPMethod,
		HTTPHost:           columns.HTTPHost,
		DBName:             columns.DBName,
		DBOperation:        columns.DBOperation,
		ExternalHTTPURL:    columns.ExternalHTTPURL,
		ExternalHTTPMethod: columns.ExternalHTTPMethod,

		Attributes: span.Attributes().AsRaw(),
		Resource:   rawSpanResourceAttributes,
	}
}

// buildLogEnv takes the resource's attributes already converted, so
// one conversion serves every record of the resource.
func buildLogEnv(rawLogResourceAttributes map[string]any, scope pcommon.InstrumentationScope, record plog.LogRecord) program.Log {
	return program.Log{
		Body:           stringifyBody(record.Body()),
		SeverityText:   record.SeverityText(),
		SeverityNumber: uint8(record.SeverityNumber()),
		TraceID:        utils.TraceIDToHexOrEmptyString(record.TraceID()),
		SpanID:         utils.SpanIDToHexOrEmptyString(record.SpanID()),
		ScopeName:      scope.Name(),

		Attributes: record.Attributes().AsRaw(),
		Resource:   rawLogResourceAttributes,
	}
}

// stringifyBody returns the body as the logs exporter stores it: bytes as
// they are, not base64.
func stringifyBody(body pcommon.Value) string {
	if body.Type() == pcommon.ValueTypeBytes {
		return string(body.Bytes().AsRaw())
	}
	return body.AsString()
}
