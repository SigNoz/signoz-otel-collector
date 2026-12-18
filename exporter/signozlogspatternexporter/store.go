package signozlogspatternexporter

import (
	"context"
	"fmt"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
)

type mappingRow struct {
	bucket      uint64
	patternID   uint64
	fingerprint string
	ts          uint64
	logID       string
}

type templateRow struct {
	bucket   uint64
	id       uint64
	template string
}

type evolutionRow struct {
	from   uint64
	to     uint64
	window uint64
}

type store interface {
	insertMappings(ctx context.Context, rows []mappingRow) error
	insertTemplates(ctx context.Context, rows []templateRow) error
	insertEvolutions(ctx context.Context, rows []evolutionRow) error
	close() error
}

// An insert returns once its rows are on their shards.
var insertSettings = clickhouse.Settings{"distributed_foreground_insert": 1}

type clickhouseStore struct {
	conn driver.Conn
	db   string
}

func newClickhouseStore(dsn, db string) (*clickhouseStore, error) {
	opts, err := clickhouse.ParseDSN(dsn)
	if err != nil {
		return nil, fmt.Errorf("parse dsn: %w", err)
	}
	conn, err := clickhouse.Open(opts)
	if err != nil {
		return nil, fmt.Errorf("open clickhouse: %w", err)
	}
	return &clickhouseStore{conn: conn, db: db}, nil
}

func (s *clickhouseStore) insertMappings(ctx context.Context, rows []mappingRow) error {
	return s.insert(ctx, "distributed_log_pattern_mappings (ts_bucket_start, pattern_id, resource_fingerprint, timestamp, log_id)", len(rows), func(b driver.Batch, i int) error {
		r := rows[i]
		return b.Append(r.bucket, r.patternID, r.fingerprint, r.ts, r.logID)
	})
}

func (s *clickhouseStore) insertTemplates(ctx context.Context, rows []templateRow) error {
	return s.insert(ctx, "distributed_log_pattern_templates (ts_bucket_start, pattern_id, template)", len(rows), func(b driver.Batch, i int) error {
		return b.Append(rows[i].bucket, rows[i].id, rows[i].template)
	})
}

func (s *clickhouseStore) insertEvolutions(ctx context.Context, rows []evolutionRow) error {
	return s.insert(ctx, "distributed_log_pattern_evolutions (from_id, to_id, window_id, kind)", len(rows), func(b driver.Batch, i int) error {
		return b.Append(rows[i].from, rows[i].to, rows[i].window, "canonical")
	})
}

func (s *clickhouseStore) insert(ctx context.Context, into string, n int, appendRow func(driver.Batch, int) error) error {
	if n == 0 {
		return nil
	}
	batch, err := s.conn.PrepareBatch(clickhouse.Context(ctx, clickhouse.WithSettings(insertSettings)), fmt.Sprintf("INSERT INTO %s.%s", s.db, into))
	if err != nil {
		return fmt.Errorf("prepare insert into %s: %w", into, err)
	}
	for i := 0; i < n; i++ {
		if err := appendRow(batch, i); err != nil {
			_ = batch.Abort()
			return fmt.Errorf("append to %s: %w", into, err)
		}
	}
	if err := batch.Send(); err != nil {
		return fmt.Errorf("insert into %s: %w", into, err)
	}
	return nil
}

func (s *clickhouseStore) close() error {
	return s.conn.Close()
}
