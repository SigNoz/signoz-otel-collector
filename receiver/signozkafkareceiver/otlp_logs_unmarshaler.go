package signozkafkareceiver // import "github.com/SigNoz/signoz-otel-collector/receiver/signozkafkareceiver"

import (
	"strings"

	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	"google.golang.org/protobuf/proto"
)

const pdataRecursionDepthError = "exceeded max recursion depth"

type otlpLogsUnmarshaler struct {
	pdata plog.ProtoUnmarshaler
}

func newOTLPLogsUnmarshaler() LogsUnmarshaler {
	return otlpLogsUnmarshaler{}
}

func (u otlpLogsUnmarshaler) Encoding() string {
	return defaultEncoding
}

func (u otlpLogsUnmarshaler) Unmarshal(buf []byte) (plog.Logs, error) {
	logs, err := u.pdata.UnmarshalLogs(buf)
	if err == nil || !strings.Contains(err.Error(), pdataRecursionDepthError) {
		return logs, err
	}

	var data logspb.LogsData
	if protoErr := proto.Unmarshal(buf, &data); protoErr != nil {
		return plog.Logs{}, protoErr
	}
	return logsFromProto(&data), nil
}

func logsFromProto(data *logspb.LogsData) plog.Logs {
	logs := plog.NewLogs()
	resourceLogsSlice := logs.ResourceLogs()
	resourceLogsSlice.EnsureCapacity(len(data.GetResourceLogs()))
	for _, resourceLogsPb := range data.GetResourceLogs() {
		resourceLogs := resourceLogsSlice.AppendEmpty()
		resourceLogs.SetSchemaUrl(resourceLogsPb.GetSchemaUrl())
		resourceFromProto(resourceLogsPb.GetResource(), resourceLogs.Resource())

		scopeLogsSlice := resourceLogs.ScopeLogs()
		scopeLogsSlice.EnsureCapacity(len(resourceLogsPb.GetScopeLogs()))
		for _, scopeLogsPb := range resourceLogsPb.GetScopeLogs() {
			scopeLogs := scopeLogsSlice.AppendEmpty()
			scopeLogs.SetSchemaUrl(scopeLogsPb.GetSchemaUrl())
			scopeFromProto(scopeLogsPb.GetScope(), scopeLogs.Scope())

			records := scopeLogs.LogRecords()
			records.EnsureCapacity(len(scopeLogsPb.GetLogRecords()))
			for _, recordPb := range scopeLogsPb.GetLogRecords() {
				logRecordFromProto(recordPb, records.AppendEmpty())
			}
		}
	}
	return logs
}

func resourceFromProto(resourcePb *resourcepb.Resource, resource pcommon.Resource) {
	resource.SetDroppedAttributesCount(resourcePb.GetDroppedAttributesCount())
	mapFromProto(resourcePb.GetAttributes(), resource.Attributes())
}

func scopeFromProto(scopePb *commonpb.InstrumentationScope, scope pcommon.InstrumentationScope) {
	scope.SetName(scopePb.GetName())
	scope.SetVersion(scopePb.GetVersion())
	scope.SetDroppedAttributesCount(scopePb.GetDroppedAttributesCount())
	mapFromProto(scopePb.GetAttributes(), scope.Attributes())
}

func logRecordFromProto(recordPb *logspb.LogRecord, record plog.LogRecord) {
	record.SetTimestamp(pcommon.Timestamp(recordPb.GetTimeUnixNano()))
	record.SetObservedTimestamp(pcommon.Timestamp(recordPb.GetObservedTimeUnixNano()))
	record.SetSeverityNumber(plog.SeverityNumber(recordPb.GetSeverityNumber()))
	record.SetSeverityText(recordPb.GetSeverityText())
	record.SetDroppedAttributesCount(recordPb.GetDroppedAttributesCount())
	record.SetFlags(plog.LogRecordFlags(recordPb.GetFlags()))
	record.SetEventName(recordPb.GetEventName())
	if traceID := recordPb.GetTraceId(); len(traceID) == len(pcommon.TraceID{}) {
		record.SetTraceID(pcommon.TraceID(traceID))
	}
	if spanID := recordPb.GetSpanId(); len(spanID) == len(pcommon.SpanID{}) {
		record.SetSpanID(pcommon.SpanID(spanID))
	}
	valueFromProto(recordPb.GetBody(), record.Body())
	mapFromProto(recordPb.GetAttributes(), record.Attributes())
}

func mapFromProto(keyValues []*commonpb.KeyValue, dest pcommon.Map) {
	dest.EnsureCapacity(len(keyValues))
	for _, keyValue := range keyValues {
		valueFromProto(keyValue.GetValue(), dest.PutEmpty(keyValue.GetKey()))
	}
}

func valueFromProto(valuePb *commonpb.AnyValue, dest pcommon.Value) {
	switch value := valuePb.GetValue().(type) {
	case *commonpb.AnyValue_StringValue:
		dest.SetStr(value.StringValue)
	case *commonpb.AnyValue_BoolValue:
		dest.SetBool(value.BoolValue)
	case *commonpb.AnyValue_IntValue:
		dest.SetInt(value.IntValue)
	case *commonpb.AnyValue_DoubleValue:
		dest.SetDouble(value.DoubleValue)
	case *commonpb.AnyValue_BytesValue:
		dest.SetEmptyBytes().FromRaw(value.BytesValue)
	case *commonpb.AnyValue_ArrayValue:
		values := value.ArrayValue.GetValues()
		slice := dest.SetEmptySlice()
		slice.EnsureCapacity(len(values))
		for _, element := range values {
			valueFromProto(element, slice.AppendEmpty())
		}
	case *commonpb.AnyValue_KvlistValue:
		mapFromProto(value.KvlistValue.GetValues(), dest.SetEmptyMap())
	}
}
