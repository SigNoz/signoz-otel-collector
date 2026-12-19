package fieldvalues

import (
	"context"
	"sync/atomic"
	"time"

	clickhouse "github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
)

const keysInsertQuery = "INSERT INTO signoz_metadata.distributed_field_keys_v2 (signal, field_context, field_name, field_data_type, last_seen)"

// A resource row has no metric name, no number and no set, which are the
// defaults of the table.
const valuesInsertQuery = "INSERT INTO signoz_metadata.distributed_field_values_sets (signal, field_context, field_name, field_data_type, string_value, resource_hash, in_hash, first_seen, last_seen, inserted_at)"

type rowWriter interface {
	// writeKeys returns only after the server has the keys, or with an error.
	writeKeys(ctx context.Context, keys []fieldKey, seen time.Time) error
	writeValues(ctx context.Context, rows []row, inserted time.Time) error
}

type clickhouseWriter struct {
	conn   driver.Conn
	signal string
	// asyncTimeout is the busy timeout of async inserts, or 0 for sync
	// inserts.
	asyncTimeout time.Duration
	// adaptiveTimeout says whether the server has the setting of the
	// adaptive timeout: 0 is not known yet, 1 is yes, 2 is no. ServerVersion
	// takes a connection and does not obey the context of the caller, so it
	// is called only until one call passes.
	adaptiveTimeout atomic.Int32
}

// insertSettings makes an insert wait for the distributed table and for the
// flush of the async insert, so that a caller marks as written only what the
// server has. With asyncTimeout 0 the insert is sync. The adaptive timeout of
// ClickHouse 24.3 and later would flush sooner under a low load, so it is
// turned off where it exists.
func (w *clickhouseWriter) insertSettings() clickhouse.Settings {
	settings := clickhouse.Settings{"insert_distributed_sync": 1}
	if w.asyncTimeout > 0 {
		settings["async_insert"] = 1
		settings["wait_for_async_insert"] = 1
		settings["async_insert_busy_timeout_ms"] = w.asyncTimeout.Milliseconds()
		adaptive := w.adaptiveTimeout.Load()
		if adaptive == 0 {
			if v, err := w.conn.ServerVersion(); err == nil {
				adaptive = 2
				if v.Version.Major > 24 || (v.Version.Major == 24 && v.Version.Minor >= 3) {
					adaptive = 1
				}
				w.adaptiveTimeout.Store(adaptive)
			}
		}
		if adaptive == 1 {
			settings["async_insert_use_adaptive_busy_timeout"] = 0
		}
	}
	return settings
}

// writeKeys inserts the keys. A nil error means that the keys are in the
// table of a shard.
func (w *clickhouseWriter) writeKeys(ctx context.Context, keys []fieldKey, seen time.Time) error {
	stmt, err := w.conn.PrepareBatch(clickhouse.Context(ctx, clickhouse.WithSettings(w.insertSettings())), keysInsertQuery)
	if err != nil {
		return err
	}
	defer func() { _ = stmt.Close() }()
	for _, k := range keys {
		if err := stmt.Append(w.signal, k.ctx.String(), k.name, k.dataType.String(), seen); err != nil {
			return err
		}
	}
	return stmt.Send()
}

// writeValues inserts the rows. A nil error means that the rows are in the
// table of a shard.
func (w *clickhouseWriter) writeValues(ctx context.Context, rows []row, inserted time.Time) error {
	stmt, err := w.conn.PrepareBatch(clickhouse.Context(ctx, clickhouse.WithSettings(w.insertSettings())), valuesInsertQuery)
	if err != nil {
		return err
	}
	defer func() { _ = stmt.Close() }()
	for _, r := range rows {
		seen := time.UnixMilli(r.seen)
		if err := stmt.Append(w.signal, contextResource.String(), r.p.name, typeString.String(), r.p.value, r.resourceHash, true, seen, seen, inserted); err != nil {
			return err
		}
	}
	return stmt.Send()
}
