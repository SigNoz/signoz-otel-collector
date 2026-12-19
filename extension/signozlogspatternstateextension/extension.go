package signozlogspatternstateextension

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"go.opentelemetry.io/collector/component"

	lp "github.com/SigNoz/signoz-otel-collector/pkg/logspattern"
)

type stateExtension struct {
	cfg  *Config
	conn clickhouse.Conn
}

var _ lp.StateSource = (*stateExtension)(nil)

func (e *stateExtension) Start(context.Context, component.Host) error { return nil }

func (e *stateExtension) Shutdown(context.Context) error { return e.conn.Close() }

// LatestState returns the newest snapshot any collector wrote within the
// lookback, or nil when there is none.
func (e *stateExtension) LatestState(ctx context.Context) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, e.cfg.Timeout)
	defer cancel()
	table := e.cfg.Database + ".distributed_log_pattern_snapshots"
	var instance string
	var ts uint64
	err := e.conn.QueryRow(ctx,
		fmt.Sprintf("SELECT instance_id, timestamp FROM %s WHERE timestamp >= ? ORDER BY timestamp DESC LIMIT 1", table),
		uint64(time.Now().Add(-e.cfg.Lookback).UnixNano()),
	).Scan(&instance, &ts)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var state string
	if err := e.conn.QueryRow(ctx,
		fmt.Sprintf("SELECT state FROM %s WHERE instance_id = ? AND timestamp = ? LIMIT 1", table),
		instance, ts,
	).Scan(&state); err != nil {
		return nil, err
	}
	return []byte(state), nil
}
