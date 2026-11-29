package fieldvalues

import (
	"context"
	"time"

	clickhouse "github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
)

const keysInsertQuery = "INSERT INTO signoz_metadata.distributed_field_keys_v2 (signal, source, field_context, field_name, field_data_type, last_seen)"

type rowWriter interface {
	// writeKeys returns only after the server has the keys, or with an error.
	writeKeys(ctx context.Context, keys []fieldKey, seen time.Time) error
}

type clickhouseWriter struct {
	conn   driver.Conn
	signal string
	source string
	// asyncTimeout is the busy timeout of async inserts, or 0 for sync
	// inserts.
	asyncTimeout time.Duration
}

// writeKeys inserts the keys and waits for the distributed table and for the
// flush of the async insert, so that a nil error means the keys are in the
// table of a shard. The adaptive timeout of ClickHouse 24.3 and later would
// flush sooner under a low load, so it is turned off where it exists.
func (w *clickhouseWriter) writeKeys(ctx context.Context, keys []fieldKey, seen time.Time) error {
	settings := clickhouse.Settings{"insert_distributed_sync": 1}
	if w.asyncTimeout > 0 {
		settings["async_insert"] = 1
		settings["wait_for_async_insert"] = 1
		settings["async_insert_busy_timeout_ms"] = w.asyncTimeout.Milliseconds()
		if v, err := w.conn.ServerVersion(); err == nil && (v.Version.Major > 24 || (v.Version.Major == 24 && v.Version.Minor >= 3)) {
			settings["async_insert_use_adaptive_busy_timeout"] = 0
		}
	}
	stmt, err := w.conn.PrepareBatch(clickhouse.Context(ctx, clickhouse.WithSettings(settings)), keysInsertQuery)
	if err != nil {
		return err
	}
	defer func() { _ = stmt.Close() }()
	for _, k := range keys {
		if err := stmt.Append(w.signal, w.source, k.ctx.String(), k.name, k.dataType.String(), seen); err != nil {
			return err
		}
	}
	return stmt.Send()
}
