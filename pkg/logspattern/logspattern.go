// Package logspattern holds what the logs pattern connector, receiver,
// processor and exporter exchange. Each batch carries one scope whose name
// says where it comes from; each log record carries one item whose kind is
// the AttrKind attribute.
package logspattern

import (
	"time"

	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"

	"github.com/SigNoz/signoz-otel-collector/constants"
)

const (
	// ScopeLocal: logs from this collector's logs pipeline; they never widen
	// the tree.
	ScopeLocal = "signozlogspattern.local"
	// ScopeShared: the pending queue read back from ClickHouse, in the same
	// order on every collector; only these widen the tree.
	ScopeShared = "signozlogspattern.shared"
	// ScopeOut: rows for the exporter to write.
	ScopeOut = "signozlogspattern.out"

	AttrKind        = "kind"
	AttrLogID       = "log_id"
	AttrFingerprint = "fingerprint"
	AttrInstance    = "instance"
	AttrWindow      = "window_id"
	AttrPatternID   = "pattern_id"
	AttrFromID      = "from_id"
	AttrToID        = "to_id"
	AttrBucket      = "bucket"
)

// Kinds of shared items.
const (
	KindStart     = "start"
	KindLine      = "line"
	KindDeparture = "departure"
	KindWindowEnd = "window_end"
	// KindHandoff: a record of a collector that left, sent again after its
	// departure's window so the others map it.
	KindHandoff = "handoff"
)

// Kinds of output rows.
const (
	KindMapping   = "mapping"
	KindRecord    = "record"
	KindTemplate  = "template"
	KindEvolution = "evolution"
	KindSnapshot  = "snapshot"
)

// A departure also goes from the processor to the exporter on shutdown,
// with AttrWindow set to the first window the processor didn't apply. The
// exporter stores that window's start as the departure record's ts.

const BucketSeconds = 1800

func Bucket(unixSeconds int64) uint64 {
	return uint64(unixSeconds / BucketSeconds * BucketSeconds)
}

// NewBatch returns logs with one scope named scope, to append items to.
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

func Message(body pcommon.Value) string {
	switch body.Type() {
	case pcommon.ValueTypeStr:
		return body.Str()
	case pcommon.ValueTypeMap:
		if v, ok := body.Map().Get("message"); ok {
			return v.AsString()
		}
	}
	return body.AsString()
}
