package signozlogspatternreceiver

import (
	"context"
	"fmt"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
)

type queued struct {
	window      uint64
	kind        string
	line        string
	logID       string
	fingerprint string
	instance    string
	ts          time.Time
}

type store interface {
	now(ctx context.Context) (time.Time, error)
	latestSnapshot(ctx context.Context, upTo uint64) (uint64, string, bool, error)
	firstWindow(ctx context.Context) (uint64, bool, error)
	// records returns windows from..to in queue order.
	records(ctx context.Context, from, to uint64) ([]queued, error)
	// instanceLines returns instance's line records of windows from..to in
	// queue order.
	instanceLines(ctx context.Context, instance string, from, to uint64) ([]queued, error)
	close() error
}

// A read fails rather than use a replica more than replicaDelaySec behind,
// which must stay under the grace so a window read is complete.
const replicaDelaySec = 10

var readSettings = clickhouse.Settings{
	"max_replica_delay_for_distributed_queries":          replicaDelaySec,
	"fallback_to_stale_replicas_for_distributed_queries": 0,
}

// Rows without a kind were written by the earlier template miner exporter.
const kindFilter = "kind IN ('line', 'departure')"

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

func (s *clickhouseStore) ctx(ctx context.Context) context.Context {
	return clickhouse.Context(ctx, clickhouse.WithSettings(readSettings))
}

func (s *clickhouseStore) now(ctx context.Context) (time.Time, error) {
	var ms int64
	if err := s.conn.QueryRow(ctx, "SELECT toUnixTimestamp64Milli(now64(3))").Scan(&ms); err != nil {
		return time.Time{}, fmt.Errorf("read server time: %w", err)
	}
	return time.UnixMilli(ms), nil
}

func (s *clickhouseStore) latestSnapshot(ctx context.Context, upTo uint64) (uint64, string, bool, error) {
	rows, err := s.conn.Query(s.ctx(ctx), fmt.Sprintf(
		`SELECT window_id, state FROM %s.distributed_log_pattern_miner_snapshots FINAL WHERE window_id <= ? AND startsWith(state, '{"version":1') ORDER BY window_id DESC LIMIT 1`, s.db), upTo)
	if err != nil {
		return 0, "", false, fmt.Errorf("read snapshot: %w", err)
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		return 0, "", false, rows.Err()
	}
	var w uint64
	var state string
	if err := rows.Scan(&w, &state); err != nil {
		return 0, "", false, fmt.Errorf("scan snapshot: %w", err)
	}
	return w, state, true, nil
}

func (s *clickhouseStore) firstWindow(ctx context.Context) (uint64, bool, error) {
	var first, n uint64
	if err := s.conn.QueryRow(s.ctx(ctx), fmt.Sprintf("SELECT min(window_id), count() FROM %s.distributed_log_pattern_miner_records WHERE %s", s.db, kindFilter)).Scan(&first, &n); err != nil {
		return 0, false, fmt.Errorf("read first window: %w", err)
	}
	return first, n > 0, nil
}

func (s *clickhouseStore) records(ctx context.Context, from, to uint64) ([]queued, error) {
	return s.query(ctx, fmt.Sprintf(
		"SELECT window_id, kind, line, log_id, resource_fingerprint, instance, ts FROM %s.distributed_log_pattern_miner_records WHERE window_id >= ? AND window_id <= ? AND %s ORDER BY window_id, log_id, cityHash64(line), line, instance", s.db, kindFilter),
		from, to)
}

func (s *clickhouseStore) query(ctx context.Context, q string, args ...any) ([]queued, error) {
	rows, err := s.conn.Query(s.ctx(ctx), q, args...)
	if err != nil {
		return nil, fmt.Errorf("read records: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []queued
	for rows.Next() {
		var q queued
		if err := rows.Scan(&q.window, &q.kind, &q.line, &q.logID, &q.fingerprint, &q.instance, &q.ts); err != nil {
			return nil, fmt.Errorf("scan record: %w", err)
		}
		out = append(out, q)
	}
	return out, rows.Err()
}

func (s *clickhouseStore) instanceLines(ctx context.Context, instance string, from, to uint64) ([]queued, error) {
	return s.query(ctx, fmt.Sprintf(
		"SELECT window_id, kind, line, log_id, resource_fingerprint, instance, ts FROM %s.distributed_log_pattern_miner_records WHERE window_id >= ? AND window_id <= ? AND instance = ? AND kind = 'line' ORDER BY window_id, log_id, cityHash64(line), line", s.db),
		from, to, instance)
}

func (s *clickhouseStore) close() error {
	return s.conn.Close()
}
