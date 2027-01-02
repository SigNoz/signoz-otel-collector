package fieldvalues

import (
	"context"
	"sync/atomic"
	"time"

	clickhouse "github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
)

// A row of logs or traces has an empty metric name.
const keysInsertQuery = "INSERT INTO signoz_metadata.distributed_field_keys_v2 (signal, metric_name, field_context, field_name, field_data_type, last_seen)"

const valuesInsertQuery = "INSERT INTO signoz_metadata.distributed_field_values_sets (signal, metric_name, field_context, field_name, field_data_type, string_value, number_value, resource_hash, attrs_hash, in_hash, first_seen, last_seen, inserted_at)"

const overLimitInsertQuery = "INSERT INTO signoz_metadata.distributed_field_days_over_limit (signal, metric_name, field_context, field_name, field_data_type, day)"

// A field has a row for each day on which a collector counted it over its
// limit, and the rows of two collectors for one day are equal. The last day
// is read as a count of days: the driver gives a Date in the time zone of
// the server.
const overLimitQuery = `SELECT metric_name, field_context, field_name, field_data_type, toUInt32(max(day))
FROM signoz_metadata.distributed_field_days_over_limit
WHERE signal = ? AND source = '' AND day >= ?
GROUP BY metric_name, field_context, field_name, field_data_type`

type rowWriter interface {
	// writeKeys returns only after the server has the keys, or with an error.
	writeKeys(ctx context.Context, keys []fieldKey, seen time.Time) error
	writeValues(ctx context.Context, rows []row, inserted time.Time) error
	writeOverLimit(ctx context.Context, fields []overField) error
	// readOverLimit returns the fields with a row since the UTC day, each
	// with the last day of its rows.
	readOverLimit(ctx context.Context, since uint64) ([]overField, error)
}

type clickhouseWriter struct {
	conn   driver.Conn
	signal string
	// asyncTimeout is the busy timeout of async inserts, or 0 for sync
	// inserts.
	asyncTimeout time.Duration
	// adaptiveTimeout says whether the server has the setting of the
	// adaptive timeout: 0 is not known yet, 1 is yes, 2 is no. ServerVersion
	// takes a connection and does not obey the context of the caller, so
	// only writeKeys calls it, outside the path of a push, and only until
	// one call passes.
	adaptiveTimeout atomic.Int32
}

// insertSettings makes an insert wait for the distributed table and for the
// flush of the async insert, so that a caller marks as written only what the
// server has. With asyncTimeout 0 the insert is sync. The adaptive timeout of
// ClickHouse 24.3 and later would flush sooner under a low load, so it is
// turned off when the server is known to have it.
func (w *clickhouseWriter) insertSettings() clickhouse.Settings {
	settings := clickhouse.Settings{"insert_distributed_sync": 1}
	if w.asyncTimeout > 0 {
		settings["async_insert"] = 1
		settings["wait_for_async_insert"] = 1
		settings["async_insert_busy_timeout_ms"] = w.asyncTimeout.Milliseconds()
		if w.adaptiveTimeout.Load() == 1 {
			settings["async_insert_use_adaptive_busy_timeout"] = 0
		}
	}
	return settings
}

// writeKeys inserts the keys. A nil error means that the keys are in the
// table of a shard.
func (w *clickhouseWriter) writeKeys(ctx context.Context, keys []fieldKey, seen time.Time) error {
	if w.asyncTimeout > 0 && w.adaptiveTimeout.Load() == 0 {
		if v, err := w.conn.ServerVersion(); err == nil {
			if v.Version.Major > 24 || (v.Version.Major == 24 && v.Version.Minor >= 3) {
				w.adaptiveTimeout.Store(1)
			} else {
				w.adaptiveTimeout.Store(2)
			}
		}
	}
	stmt, err := w.conn.PrepareBatch(clickhouse.Context(ctx, clickhouse.WithSettings(w.insertSettings())), keysInsertQuery)
	if err != nil {
		return err
	}
	defer func() { _ = stmt.Close() }()
	for _, k := range keys {
		if err := stmt.Append(w.signal, k.metricName(), k.ctx.String(), k.name, k.dataType.String(), seen); err != nil {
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
		if err := stmt.Append(w.signal, r.key.metricName(), r.key.ctx.String(), r.key.name, r.key.dataType.String(), r.str, r.num, r.resourceHash, r.attrsHash, r.inHash, seen, seen, inserted); err != nil {
			return err
		}
	}
	return stmt.Send()
}

func (w *clickhouseWriter) writeOverLimit(ctx context.Context, fields []overField) error {
	stmt, err := w.conn.PrepareBatch(clickhouse.Context(ctx, clickhouse.WithSettings(w.insertSettings())), overLimitInsertQuery)
	if err != nil {
		return err
	}
	defer func() { _ = stmt.Close() }()
	for _, f := range fields {
		if err := stmt.Append(w.signal, f.key.metricName(), f.key.ctx.String(), f.key.name, f.key.dataType.String(), dayString(f.day)); err != nil {
			return err
		}
	}
	return stmt.Send()
}

func (w *clickhouseWriter) readOverLimit(ctx context.Context, since uint64) ([]overField, error) {
	rows, err := w.conn.Query(ctx, overLimitQuery, w.signal, dayString(since))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var fields []overField
	for rows.Next() {
		var metric, contextName, name, typeName string
		var day uint32
		if err := rows.Scan(&metric, &contextName, &name, &typeName, &day); err != nil {
			return nil, err
		}
		// A later version of the writer can have a context or a data type
		// that this version does not know. It has no field with such a key.
		k := fieldKey{name: name, metric: metric}
		var okContext, okType bool
		k.ctx, okContext = parseFieldContext(contextName)
		k.dataType, okType = parseDataType(typeName)
		if okContext && okType {
			fields = append(fields, overField{key: k, day: uint64(day)})
		}
	}
	return fields, rows.Err()
}

// dayString gives the UTC day as a date. The driver takes a time for a Date
// column in the time zone of the server, and a date as it is.
func dayString(day uint64) string {
	return time.Unix(int64(day)*86400, 0).UTC().Format(time.DateOnly)
}
