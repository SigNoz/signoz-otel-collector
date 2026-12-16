package signoztemplateminerexporter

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
	bucket      uint64
	fingerprint string
	ts          uint64
	logID       string
	patternID   uint64
}

// store is what the reconciler needs from ClickHouse. windowRecords and
// ownRecords return records in replay order: window, ts, line hash, line.
type store interface {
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

// An insert returns once its rows are on their shards. A read fails rather than
// use a replica that lags more than replicaDelaySec, which must stay under the
// grace so a closed window is complete on every replica read.
const replicaDelaySec = 10

var (
	insertSettings = clickhouse.Settings{"distributed_foreground_insert": 1}
	readSettings   = clickhouse.Settings{
		"max_replica_delay_for_distributed_queries":          replicaDelaySec,
		"fallback_to_stale_replicas_for_distributed_queries": 0,
	}
)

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

func (s *clickhouseStore) now(ctx context.Context) (time.Time, error) {
	var ms int64
	if err := s.conn.QueryRow(ctx, "SELECT toUnixTimestamp64Milli(now64(3))").Scan(&ms); err != nil {
		return time.Time{}, fmt.Errorf("read server time: %w", err)
	}
	return time.UnixMilli(ms), nil
}

func (s *clickhouseStore) insertRecords(ctx context.Context, instance string, records []record) error {
	return s.insert(ctx, "distributed_log_pattern_miner_records (ts, line, provisional_id, instance)", len(records), func(b driver.Batch, i int) error {
		r := records[i]
		return b.Append(time.Unix(0, r.ts), r.line, r.provID, instance)
	})
}

func (s *clickhouseStore) windowRecords(ctx context.Context, from, to uint64) ([]windowRecord, error) {
	rows, err := s.conn.Query(clickhouse.Context(ctx, clickhouse.WithSettings(readSettings)), fmt.Sprintf(
		"SELECT window_id, line, provisional_id FROM %s.distributed_log_pattern_miner_records WHERE window_id >= ? AND window_id <= ? ORDER BY window_id, ts, cityHash64(line), line", s.db),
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
	rows, err := s.conn.Query(clickhouse.Context(ctx, clickhouse.WithSettings(readSettings)), fmt.Sprintf(
		"SELECT line FROM %s.distributed_log_pattern_miner_records WHERE window_id > ? AND instance = ? ORDER BY window_id, ts, cityHash64(line), line", s.db),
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
	if err := s.conn.QueryRow(clickhouse.Context(ctx, clickhouse.WithSettings(readSettings)), fmt.Sprintf("SELECT min(window_id), count() FROM %s.distributed_log_pattern_miner_records", s.db)).Scan(&first, &n); err != nil {
		return 0, false, fmt.Errorf("read first window: %w", err)
	}
	return first, n > 0, nil
}

func (s *clickhouseStore) latestSnapshot(ctx context.Context, upTo uint64) (uint64, []byte, bool, error) {
	rows, err := s.conn.Query(clickhouse.Context(ctx, clickhouse.WithSettings(readSettings)), fmt.Sprintf(
		"SELECT window_id, state FROM %s.distributed_log_pattern_miner_snapshots FINAL WHERE window_id <= ? ORDER BY window_id DESC LIMIT 1", s.db), upTo)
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
	return s.insert(ctx, "distributed_log_pattern_miner_snapshots (window_id, state)", 1, func(b driver.Batch, _ int) error {
		return b.Append(window, string(state))
	})
}

func (s *clickhouseStore) insertPatterns(ctx context.Context, rows []patternRow) error {
	return s.insert(ctx, "distributed_log_pattern_templates (ts_bucket_start, pattern_id, template)", len(rows), func(b driver.Batch, i int) error {
		return b.Append(rows[i].bucket, rows[i].id, rows[i].template)
	})
}

func (s *clickhouseStore) insertChanges(ctx context.Context, rows []changeRow) error {
	return s.insert(ctx, "distributed_log_pattern_evolutions (from_id, to_id, window_id, kind)", len(rows), func(b driver.Batch, i int) error {
		return b.Append(rows[i].from, rows[i].to, rows[i].window, rows[i].kind)
	})
}

func (s *clickhouseStore) latestChanges(ctx context.Context) (map[uint64]uint64, error) {
	rows, err := s.conn.Query(clickhouse.Context(ctx, clickhouse.WithSettings(readSettings)), fmt.Sprintf(
		"SELECT from_id, argMax(to_id, window_id) FROM %s.distributed_log_pattern_evolutions GROUP BY from_id", s.db))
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
	return s.insert(ctx, "distributed_log_pattern_mappings (ts_bucket_start, pattern_id, resource_fingerprint, timestamp, log_id)", len(rows), func(b driver.Batch, i int) error {
		r := rows[i]
		return b.Append(r.bucket, r.patternID, r.fingerprint, r.ts, r.logID)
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
