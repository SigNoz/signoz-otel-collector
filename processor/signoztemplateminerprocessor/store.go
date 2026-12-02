package signoztemplateminerprocessor

import (
	"context"
	"fmt"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
)

type record struct {
	ts     int64
	line   string
	provID uint64
}

type windowRecord struct {
	window uint64
	line   string
	provID uint64
}

type patternRow struct {
	bucket   uint64
	id       uint64
	template string
}

type changeRow struct {
	from   uint64
	to     uint64
	window uint64
	kind   string
}

type mapRow struct {
	bucket    uint64
	logID     string
	patternID uint64
}

// store is what the reconciler needs from ClickHouse. windowRecords and
// ownRecords return records in replay order: window, ts, line hash, line.
type store interface {
	createTables(ctx context.Context) error
	now(ctx context.Context) (time.Time, error)
	insertRecords(ctx context.Context, instance string, records []record) error
	windowRecords(ctx context.Context, from, to uint64) ([]windowRecord, error)
	ownRecords(ctx context.Context, instance string, after uint64) ([]string, error)
	firstWindow(ctx context.Context) (uint64, bool, error)
	latestSnapshot(ctx context.Context, upTo uint64) (uint64, []byte, bool, error)
	insertSnapshot(ctx context.Context, window uint64, state []byte) error
	insertPatterns(ctx context.Context, rows []patternRow) error
	insertChanges(ctx context.Context, rows []changeRow) error
	latestChanges(ctx context.Context) (map[uint64]uint64, error)
	insertMap(ctx context.Context, rows []mapRow) error
	close() error
}

type clickhouseStore struct {
	conn      driver.Conn
	db        string
	windowSec int64
}

func newClickhouseStore(dsn, db string, window time.Duration) (*clickhouseStore, error) {
	opts, err := clickhouse.ParseDSN(dsn)
	if err != nil {
		return nil, fmt.Errorf("parse dsn: %w", err)
	}
	conn, err := clickhouse.Open(opts)
	if err != nil {
		return nil, fmt.Errorf("open clickhouse: %w", err)
	}
	return &clickhouseStore{conn: conn, db: db, windowSec: int64(window / time.Second)}, nil
}

func (s *clickhouseStore) createTables(ctx context.Context) error {
	statements := []string{
		`CREATE TABLE IF NOT EXISTS %[1]s.pattern_records (
			ts DateTime64(9),
			line String,
			prov_id UInt64,
			instance LowCardinality(String),
			inserted_at DateTime64(3) DEFAULT now64(3),
			window_id UInt64 MATERIALIZED intDiv(toUnixTimestamp(inserted_at), %[2]d)
		) ENGINE = MergeTree
		ORDER BY (window_id, ts, cityHash64(line))
		TTL toDateTime(inserted_at) + INTERVAL 1 DAY`,
		`CREATE TABLE IF NOT EXISTS %[1]s.pattern_snapshots (
			window_id UInt64,
			state String CODEC(ZSTD(3)),
			created_at DateTime DEFAULT now()
		) ENGINE = ReplacingMergeTree(created_at)
		ORDER BY window_id
		TTL created_at + INTERVAL 2 DAY`,
		`CREATE TABLE IF NOT EXISTS %[1]s.log_patterns (
			ts_bucket_start UInt64,
			pattern_id UInt64,
			template String,
			updated_at DateTime DEFAULT now()
		) ENGINE = ReplacingMergeTree(updated_at)
		ORDER BY (ts_bucket_start, pattern_id)`,
		`CREATE TABLE IF NOT EXISTS %[1]s.pattern_changes (
			from_id UInt64,
			to_id UInt64,
			window_id UInt64,
			kind LowCardinality(String),
			updated_at DateTime64(3) DEFAULT now64(3)
		) ENGINE = ReplacingMergeTree(window_id)
		ORDER BY from_id`,
		`CREATE TABLE IF NOT EXISTS %[1]s.log_pattern_map (
			ts_bucket_start UInt64,
			log_id String,
			pattern_id UInt64
		) ENGINE = MergeTree
		ORDER BY (ts_bucket_start, pattern_id, log_id)`,
	}
	for _, stmt := range statements {
		if err := s.conn.Exec(ctx, fmt.Sprintf(stmt, s.db, s.windowSec)); err != nil {
			return fmt.Errorf("create table: %w", err)
		}
	}
	return nil
}

func (s *clickhouseStore) now(ctx context.Context) (time.Time, error) {
	var ms int64
	if err := s.conn.QueryRow(ctx, "SELECT toUnixTimestamp64Milli(now64(3))").Scan(&ms); err != nil {
		return time.Time{}, fmt.Errorf("read server time: %w", err)
	}
	return time.UnixMilli(ms), nil
}

func (s *clickhouseStore) insertRecords(ctx context.Context, instance string, records []record) error {
	return s.insert(ctx, "pattern_records (ts, line, prov_id, instance)", len(records), func(b driver.Batch, i int) error {
		r := records[i]
		return b.Append(time.Unix(0, r.ts), r.line, r.provID, instance)
	})
}

func (s *clickhouseStore) windowRecords(ctx context.Context, from, to uint64) ([]windowRecord, error) {
	rows, err := s.conn.Query(ctx, fmt.Sprintf(
		"SELECT window_id, line, prov_id FROM %s.pattern_records WHERE window_id >= ? AND window_id <= ? ORDER BY window_id, ts, cityHash64(line), line", s.db),
		from, to)
	if err != nil {
		return nil, fmt.Errorf("read records: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []windowRecord
	for rows.Next() {
		var r windowRecord
		if err := rows.Scan(&r.window, &r.line, &r.provID); err != nil {
			return nil, fmt.Errorf("scan record: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *clickhouseStore) ownRecords(ctx context.Context, instance string, after uint64) ([]string, error) {
	rows, err := s.conn.Query(ctx, fmt.Sprintf(
		"SELECT line FROM %s.pattern_records WHERE window_id > ? AND instance = ? ORDER BY window_id, ts, cityHash64(line), line", s.db),
		after, instance)
	if err != nil {
		return nil, fmt.Errorf("read own records: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			return nil, fmt.Errorf("scan own record: %w", err)
		}
		out = append(out, line)
	}
	return out, rows.Err()
}

func (s *clickhouseStore) firstWindow(ctx context.Context) (uint64, bool, error) {
	var first, n uint64
	if err := s.conn.QueryRow(ctx, fmt.Sprintf("SELECT min(window_id), count() FROM %s.pattern_records", s.db)).Scan(&first, &n); err != nil {
		return 0, false, fmt.Errorf("read first window: %w", err)
	}
	return first, n > 0, nil
}

func (s *clickhouseStore) latestSnapshot(ctx context.Context, upTo uint64) (uint64, []byte, bool, error) {
	rows, err := s.conn.Query(ctx, fmt.Sprintf(
		"SELECT window_id, state FROM %s.pattern_snapshots FINAL WHERE window_id <= ? ORDER BY window_id DESC LIMIT 1", s.db), upTo)
	if err != nil {
		return 0, nil, false, fmt.Errorf("read snapshot: %w", err)
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		return 0, nil, false, rows.Err()
	}
	var window uint64
	var state string
	if err := rows.Scan(&window, &state); err != nil {
		return 0, nil, false, fmt.Errorf("scan snapshot: %w", err)
	}
	return window, []byte(state), true, nil
}

func (s *clickhouseStore) insertSnapshot(ctx context.Context, window uint64, state []byte) error {
	return s.insert(ctx, "pattern_snapshots (window_id, state)", 1, func(b driver.Batch, _ int) error {
		return b.Append(window, string(state))
	})
}

func (s *clickhouseStore) insertPatterns(ctx context.Context, rows []patternRow) error {
	return s.insert(ctx, "log_patterns (ts_bucket_start, pattern_id, template)", len(rows), func(b driver.Batch, i int) error {
		return b.Append(rows[i].bucket, rows[i].id, rows[i].template)
	})
}

func (s *clickhouseStore) insertChanges(ctx context.Context, rows []changeRow) error {
	return s.insert(ctx, "pattern_changes (from_id, to_id, window_id, kind)", len(rows), func(b driver.Batch, i int) error {
		return b.Append(rows[i].from, rows[i].to, rows[i].window, rows[i].kind)
	})
}

func (s *clickhouseStore) latestChanges(ctx context.Context) (map[uint64]uint64, error) {
	rows, err := s.conn.Query(ctx, fmt.Sprintf(
		"SELECT from_id, argMax(to_id, window_id) FROM %s.pattern_changes GROUP BY from_id", s.db))
	if err != nil {
		return nil, fmt.Errorf("read changes: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[uint64]uint64{}
	for rows.Next() {
		var from, to uint64
		if err := rows.Scan(&from, &to); err != nil {
			return nil, fmt.Errorf("scan change: %w", err)
		}
		out[from] = to
	}
	return out, rows.Err()
}

func (s *clickhouseStore) insertMap(ctx context.Context, rows []mapRow) error {
	return s.insert(ctx, "log_pattern_map (ts_bucket_start, log_id, pattern_id)", len(rows), func(b driver.Batch, i int) error {
		return b.Append(rows[i].bucket, rows[i].logID, rows[i].patternID)
	})
}

func (s *clickhouseStore) insert(ctx context.Context, into string, n int, appendRow func(driver.Batch, int) error) error {
	if n == 0 {
		return nil
	}
	batch, err := s.conn.PrepareBatch(ctx, fmt.Sprintf("INSERT INTO %s.%s", s.db, into))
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
