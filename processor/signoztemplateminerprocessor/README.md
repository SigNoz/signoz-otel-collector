# Template miner processor

Puts each log body into a Drain3 pattern (`github.com/SigNoz/baseplate.go/drain3miner`). Collectors learn patterns on their own and agree on them through ClickHouse. Status: development, for testing.

## How it works

- **Local miner.** A line that fits a canonical pattern exactly gets that pattern's ID right away, in the `signoz.pattern.id` attribute. Any other line goes through this collector's local miner.
- **Records.** A line that creates or widens a local pattern is a record. Records are inserted into `pattern_records` every `window`. ClickHouse puts each record in a window based on when it was inserted, so every collector agrees which window it is in.
- **Canonical tree.** A window closes `grace` after it ends. Every collector then replays the closed windows' records, sorted by `(window, ts, cityHash64(line), line)`, on top of the previous canonical tree. Same records in the same order give the same tree on every collector.
- **Local tree after a close.** The local miner is rebuilt as the canonical tree plus this collector's records from windows still open.
- **Held lines.** A line that doesn't fit a canonical pattern is held: the collector keeps its log ID and text in memory until the window holding its record closes. The log itself is exported right away, without a pattern ID. When the window closes, the line is matched against the canonical tree and a `log_id → pattern_id` row goes into `log_pattern_map`. The log ID is the `signoz.__internal__.log_id` attribute: the processor sets it if no earlier processor did, and the ClickHouse logs exporter stores it as the log's ID.
- **Over `max_held`.** Lines beyond the cap keep their provisional (local) pattern ID, with `signoz.pattern.provisional = true`.
- **Pattern changes.** When a canonical pattern widens, its ID changes. The change goes into `pattern_changes`, flattened to one hop, and so does each provisional ID → canonical ID. Rows are versioned by window: the current ID is `argMax(to_id, window_id)` per `from_id`. A row with `to_id = from_id` means the ID is canonical again.
- **Snapshots.** The canonical tree is written to `pattern_snapshots` every `snapshot_every` windows. A new or restarted collector loads the latest snapshot and replays only the records after it.

## Pipeline

Place it after the processors that set the log body (pipelines, normalizer) and before `batch`. It mines `body` when it is a string, otherwise `body.message`.

## Configuration

```yaml
processors:
  signoztemplateminer:
    dsn: tcp://localhost:9000      # ClickHouse
    database: signoz_logs
    instance: ""                   # defaults to the hostname
    depth: 4
    sim_threshold: 0.4
    max_clusters: 0                # 0 keeps every pattern
    window: 10s
    grace: 30s
    max_held: 200000
    snapshot_every: 360            # windows
    create_tables: true            # CREATE TABLE IF NOT EXISTS on first sync
```

## Tables

All are created in `database`, on a single node (no `ON CLUSTER` or Distributed tables).

| Table | Rows |
|---|---|
| `pattern_records` | Lines that created or widened a local pattern. `window_id` is materialized from `inserted_at`. TTL 1 day. |
| `pattern_snapshots` | Canonical tree state after a window. TTL 2 days. |
| `log_patterns` | Canonical pattern ID → template, per 30-minute `ts_bucket_start`. |
| `pattern_changes` | `from_id → to_id`, canonical widenings and provisional IDs. |
| `log_pattern_map` | `log_id → pattern_id` for held lines. |

## Tests

`TestClickhouseStore_TwoInstances` runs two collectors against a real ClickHouse when `TEMPLATEMINER_CLICKHOUSE_DSN` is set, e.g. `TEMPLATEMINER_CLICKHOUSE_DSN=tcp://127.0.0.1:9000 go test ./processor/signoztemplateminerprocessor/`.
