package signozlogspatternexporter

import (
	"time"

	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"

	"github.com/SigNoz/signoz-otel-collector/constants"
)

const bucketSeconds = 1800

func bucket(unixSeconds int64) uint64 {
	return uint64(unixSeconds / bucketSeconds * bucketSeconds)
}

// message is the text stored as body_v2.message: the body itself when it
// is not a map, else its message key, or "" when that key is missing.
func message(body pcommon.Value) string {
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

func logID(lr plog.LogRecord) string {
	if v, ok := lr.Attributes().Get(constants.LogIDAttributeKey); ok {
		return v.Str()
	}
	return ""
}

// recordTime is the log's timestamp in nanoseconds, chosen as the logs
// exporter chooses it.
func recordTime(lr plog.LogRecord, now time.Time) uint64 {
	for _, ts := range []pcommon.Timestamp{lr.Timestamp(), lr.ObservedTimestamp()} {
		if ts != 0 {
			return uint64(ts)
		}
	}
	return uint64(now.UnixNano())
}
