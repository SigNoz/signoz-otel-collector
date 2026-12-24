package changes

import (
	"context"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
)

const insertRowsQuery = "INSERT INTO signoz_metadata.distributed_changes (kind, signal, labels, source, event_name, event_id, first_reported_unix_milli, last_reported_unix_milli, metadata)"

// cappedVersionsQuery returns, for each service with the limit of versions in the day, its earliest versions.
const cappedVersionsQuery = `SELECT service, environment, arraySlice(arrayMap(x -> x.2, arraySort(groupArray((first_reported, version)))), 1, ?) AS versions
FROM (
	SELECT labels['service.name'] AS service, labels['deployment.environment.name'] AS environment, labels['service.version'] AS version, min(first_reported_unix_milli) AS first_reported
	FROM signoz_metadata.distributed_changes
	WHERE kind = ? AND source = ? AND signal = ? AND last_reported_unix_milli >= ?
	GROUP BY service, environment, version
)
GROUP BY service, environment
HAVING count() >= ?`

type cappedService struct {
	service     string
	environment string
	versions    []string
}

type rowWriter interface {
	writeRows(ctx context.Context, rows []Row) error
	readCappedServices(ctx context.Context, signal string, sinceUnixMilli uint64, limit int) ([]cappedService, error)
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

func (w *clickhouseWriter) readCappedServices(ctx context.Context, signal string, sinceUnixMilli uint64, limit int) ([]cappedService, error) {
	rows, err := w.conn.Query(ctx, cappedVersionsQuery, limit, KindDeployment, SourceDetected, signal, sinceUnixMilli, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var services []cappedService
	for rows.Next() {
		var service cappedService
		if err := rows.Scan(&service.service, &service.environment, &service.versions); err != nil {
			return nil, err
		}
		services = append(services, service)
	}
	return services, rows.Err()
}
