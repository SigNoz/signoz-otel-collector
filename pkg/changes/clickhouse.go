package changes

import (
	"context"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
)

const insertRowsQuery = "INSERT INTO signoz_metadata.distributed_changes (kind, signal, labels, source, event_name, event_id, first_reported_unix_milli, last_reported_unix_milli, metadata)"

type rowWriter interface {
	writeRows(ctx context.Context, rows []Row) error
}

type clickhouseWriter struct {
	conn driver.Conn
}

func (w *clickhouseWriter) writeRows(ctx context.Context, rows []Row) error {
	statement, err := w.conn.PrepareBatch(ctx, insertRowsQuery, driver.WithReleaseConnection())
	if err != nil {
		return err
	}
	defer func() { _ = statement.Close() }()

	for i := range rows {
		row := &rows[i]
		if err := statement.Append(
			row.Kind,
			row.Signal,
			row.Labels.Values,
			row.Source,
			row.EventName,
			row.EventID,
			row.UnixMilli,
			row.UnixMilli,
			[]any{row.UnixMilli, row.MetadataAttributes},
		); err != nil {
			return err
		}
	}
	return statement.Send()
}
