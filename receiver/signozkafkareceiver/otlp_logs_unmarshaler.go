package signozkafkareceiver // import "github.com/SigNoz/signoz-otel-collector/receiver/signozkafkareceiver"

import (
	"fmt"
	"strings"

	"go.opentelemetry.io/collector/pdata/plog"
	"google.golang.org/protobuf/encoding/protowire"
)

// pdata's ErrRecursionDepth lives in an internal package, so it is matched by message.
const errRecursionDepthMsg = "exceeded max recursion depth"

// Field numbers from opentelemetry/proto/logs/v1/logs.proto.
const (
	logsDataResourceLogs            protowire.Number = 1
	resourceLogsScopeLogs           protowire.Number = 2
	resourceLogsDeprecatedScopeLogs protowire.Number = 1000
	scopeLogsLogRecords             protowire.Number = 2
)

// droppedLogRecordsError is returned with the decoded logs when records were dropped.
type droppedLogRecordsError struct {
	dropped int
	cause   error
}

func (e *droppedLogRecordsError) Error() string {
	return fmt.Sprintf("dropped %d log records: %v", e.dropped, e.cause)
}

func (e *droppedLogRecordsError) Unwrap() error {
	return e.cause
}

// otlpLogsUnmarshaler decodes otlp_proto logs. When a message exceeds pdata's nesting
// limit, only the records that exceed it are dropped, with a *droppedLogRecordsError.
type otlpLogsUnmarshaler struct {
	unmarshaler plog.ProtoUnmarshaler
}

func newOTLPLogsUnmarshaler() LogsUnmarshaler {
	return otlpLogsUnmarshaler{}
}

func (o otlpLogsUnmarshaler) Encoding() string {
	return defaultEncoding
}

func (o otlpLogsUnmarshaler) Unmarshal(buf []byte) (plog.Logs, error) {
	logs, err := o.unmarshaler.UnmarshalLogs(buf)
	if err == nil || !isRecursionDepthErr(err) {
		return logs, err
	}

	kept, dropped, ok := o.dropTooDeepRecords(buf)
	if !ok {
		return plog.Logs{}, err
	}
	logs, keptErr := o.unmarshaler.UnmarshalLogs(kept)
	if keptErr != nil {
		return plog.Logs{}, err
	}
	return logs, &droppedLogRecordsError{dropped: dropped, cause: err}
}

// dropTooDeepRecords rebuilds the LogsData without records that exceed the nesting limit,
// decoding each record with its resource and scope. Resource and scope logs left without
// records are removed. Any other decode failure returns ok false.
func (o otlpLogsUnmarshaler) dropTooDeepRecords(buf []byte) (kept []byte, dropped int, ok bool) {
	resourceLogs, err := splitFields(buf)
	if err != nil {
		return nil, 0, false
	}
	for _, rl := range resourceLogs {
		if rl.num != logsDataResourceLogs || rl.typ != protowire.BytesType {
			kept = append(kept, rl.raw...)
			continue
		}
		rlFields, err := splitFields(rl.val)
		if err != nil {
			return nil, 0, false
		}
		var rlHeader []byte
		for _, f := range rlFields {
			if !isScopeLogsField(f) {
				rlHeader = append(rlHeader, f.raw...)
			}
		}

		var keptScopeLogs []byte
		for _, sl := range rlFields {
			if !isScopeLogsField(sl) {
				continue
			}
			slFields, err := splitFields(sl.val)
			if err != nil {
				return nil, 0, false
			}
			var slHeader, keptRecords []byte
			for _, f := range slFields {
				if f.num != scopeLogsLogRecords {
					slHeader = append(slHeader, f.raw...)
				}
			}
			for _, rec := range slFields {
				if rec.num != scopeLogsLogRecords {
					continue
				}
				probe := appendMessage(nil, logsDataResourceLogs, rlHeader, appendMessage(nil, sl.num, slHeader, rec.raw))
				if _, err := o.unmarshaler.UnmarshalLogs(probe); err != nil {
					if !isRecursionDepthErr(err) {
						return nil, 0, false
					}
					dropped++
					continue
				}
				keptRecords = append(keptRecords, rec.raw...)
			}
			if len(keptRecords) > 0 {
				keptScopeLogs = appendMessage(keptScopeLogs, sl.num, slHeader, keptRecords)
			}
		}
		if len(keptScopeLogs) > 0 {
			kept = appendMessage(kept, logsDataResourceLogs, rlHeader, keptScopeLogs)
		}
	}
	return kept, dropped, true
}

func isRecursionDepthErr(err error) bool {
	return strings.Contains(err.Error(), errRecursionDepthMsg)
}

func isScopeLogsField(f protoField) bool {
	return f.typ == protowire.BytesType && (f.num == resourceLogsScopeLogs || f.num == resourceLogsDeprecatedScopeLogs)
}

type protoField struct {
	num protowire.Number
	typ protowire.Type
	// raw is the encoded tag and value.
	raw []byte
	// val is the payload of a length-delimited field.
	val []byte
}

func splitFields(b []byte) ([]protoField, error) {
	var fields []protoField
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return nil, protowire.ParseError(n)
		}
		m := protowire.ConsumeFieldValue(num, typ, b[n:])
		if m < 0 {
			return nil, protowire.ParseError(m)
		}
		f := protoField{num: num, typ: typ, raw: b[:n+m]}
		if typ == protowire.BytesType {
			f.val, _ = protowire.ConsumeBytes(b[n:])
		}
		fields = append(fields, f)
		b = b[n+m:]
	}
	return fields, nil
}

// appendMessage appends a length-delimited field num whose payload is parts concatenated.
func appendMessage(b []byte, num protowire.Number, parts ...[]byte) []byte {
	size := 0
	for _, p := range parts {
		size += len(p)
	}
	b = protowire.AppendTag(b, num, protowire.BytesType)
	b = protowire.AppendVarint(b, uint64(size))
	for _, p := range parts {
		b = append(b, p...)
	}
	return b
}
