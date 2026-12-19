// Package logspattern holds what the logs pattern processor and exporter
// exchange: batches with one ScopeOut scope, each record one row whose kind
// is the AttrKind attribute.
package logspattern

import (
	"context"
	"time"

	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"

	"github.com/SigNoz/signoz-otel-collector/constants"
)

const (
	// ScopeOut: rows for the exporter to write.
	ScopeOut = "signozlogspattern.out"

	AttrKind        = "kind"
	AttrLogID       = "log_id"
	AttrFingerprint = "fingerprint"
	AttrInstanceID  = "instance_id"
	AttrPatternID   = "pattern_id"
	// AttrFromID is 0 for a new pattern.
	AttrFromID = "from_id"
)

const (
	// KindMapping: a log's pattern.
	KindMapping = "mapping"
	// KindChange: a pattern that is new or widens, template as the body,
	// timestamp when it changed.
	KindChange = "change"
	// KindSnapshot: the collector's miner state as the body, timestamp when
	// it was taken.
	KindSnapshot = "snapshot"
)

// StateSource gives a starting processor the miner state to load. Nil
// state means none was found.
type StateSource interface {
	LatestState(ctx context.Context) ([]byte, error)
}

// NewBatch returns logs with one scope named scope, to append records to.
func NewBatch(scope string) (plog.Logs, plog.LogRecordSlice) {
	ld := plog.NewLogs()
	sl := ld.ResourceLogs().AppendEmpty().ScopeLogs().AppendEmpty()
	sl.Scope().SetName(scope)
	return ld, sl.LogRecords()
}

func Uint(lr plog.LogRecord, key string) uint64 {
	if v, ok := lr.Attributes().Get(key); ok {
		return uint64(v.Int())
	}
	return 0
}

func Str(lr plog.LogRecord, key string) string {
	if v, ok := lr.Attributes().Get(key); ok {
		return v.Str()
	}
	return ""
}

func PutUint(lr plog.LogRecord, key string, v uint64) {
	lr.Attributes().PutInt(key, int64(v))
}

func LogID(lr plog.LogRecord) string {
	return Str(lr, constants.LogIDAttributeKey)
}

// RecordTime is the log's timestamp in nanoseconds, chosen as the logs
// exporter chooses it.
func RecordTime(lr plog.LogRecord, now time.Time) uint64 {
	for _, ts := range []pcommon.Timestamp{lr.Timestamp(), lr.ObservedTimestamp()} {
		if ts != 0 {
			return uint64(ts)
		}
	}
	return uint64(now.UnixNano())
}

// Message is the text stored as body_v2.message: the body itself when it
// is not a map, else its message key, or "" when that key is missing.
func Message(body pcommon.Value) string {
	switch body.Type() {
	case pcommon.ValueTypeMap:
		if v, ok := body.Map().Get("message"); ok {
			return v.AsString()
		}
		return ""
	case pcommon.ValueTypeBytes:
		return string(body.Bytes().AsRaw())
	default:
		return body.AsString()
	}
}
