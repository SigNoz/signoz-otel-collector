# Logs patterns

Four components mine log bodies into Drain3 patterns and write one `(log_id, pattern_id)` row per log. Collectors share one pattern tree through a pending queue in ClickHouse. Status: development, for testing.

| Component | Type | Role |
|---|---|---|
| `signozlogspatternconnector` | connector (logs → logs) | Copies each log's message, ID, timestamp and resource fingerprint into its own queue and sends them on as **local** items. Drops logs when the queue is full; never blocks the logs pipeline. |
| `signozlogspatternreceiver` | receiver | Reads the pending queue in closed windows and sends it on as **shared** items, in the same order on every collector. |
| `signozlogspatternprocessor` | processor | Holds the tree. Decides per item. |
| `signozlogspatternexporter` | exporter | Writes the processor's rows. |

## How it works

- **Local item that fits a pattern:** mapping row now.
- **Local item that doesn't fit:** the tree is not changed; the line goes to the pending queue (`log_pattern_miner_records`) with its `log_id`, fingerprint and this collector's `instance`.
- **Shared item:** applied to the tree (`Process`), one at a time in queue order, so every collector builds the same tree. A new or wider pattern writes a template row and an evolution (old → new ID, kept one hop deep). The collector named in `instance` writes the mapping row.
- **Queue order:** windows of 10 s by server insert time (`window_id`), read 30 s after they end, ordered by `window_id, log_id`. `log_id` alone can't be the cursor: it is a KSUID from the log's own timestamp.
- **Start:** the receiver sends the latest snapshot first, then the windows after it. Logs arriving before that go to the queue and are mapped when they come back.
- **Snapshots:** every `snapshot_every` windows the tree (and the evolution map) is written to `log_pattern_miner_snapshots`; every collector writes the same row.
- **Graceful shutdown:** the connector drains; the processor sends the first window it didn't apply; the exporter writes what is left and then a `departure` record whose `ts` is that window's start. Every other receiver, on reading it, re-reads the leaver's records from that window up to the departure's and sends them as handoff items after the window; every processor maps them with the pattern they fit. The leaver mapped none of them, so each log gets one row. Nothing is kept in memory for this.
- **Crash:** logs in memory and the leaver's pending records get no mapping.
- **Without the receiver (V0):** set `widen_local: true` on the processor; each collector then mines on its own.

## Pipeline

```yaml
receivers:
  signozlogspatternreceiver:
    dsn: tcp://localhost:9000
    database: signoz_logs
    grace: 30s
connectors:
  signozlogspatternconnector:
    queue_size: 100000
processors:
  signozidgenerator: {}
  signozlogspatternprocessor:
    depth: 4
    sim_threshold: 0.4
    snapshot_every: 360   # windows
exporters:
  signozlogspatternexporter:
    dsn: tcp://localhost:9000
    database: signoz_logs
service:
  pipelines:
    logs:
      processors: [..., signozidgenerator, batch]
      exporters: [clickhouselogsexporter, ..., signozlogspatternconnector]
    logs/patterns:
      receivers: [signozlogspatternconnector, signozlogspatternreceiver]
      processors: [signozlogspatternprocessor]
      exporters: [signozlogspatternexporter]
```

`instance` on the processor and the exporter defaults to the hostname; if set, both must match.

## Tables

All in `signoz_logs`, read and written through their `distributed_` tables.

- `log_pattern_mappings`: one row per log. ReplacingMergeTree, ORDER BY `(ts_bucket_start, pattern_id, resource_fingerprint, timestamp, log_id)`.
- `log_pattern_templates`, `log_pattern_evolutions`: as in logs migration 2009.
- `log_pattern_miner_records`: the pending queue. Needs `log_id String`, `resource_fingerprint LowCardinality(String)` and `kind LowCardinality(String)` (`line` / `departure`) on top of migration 2009. Rows with an empty `kind` are ignored.
- `log_pattern_miner_snapshots`: as in migration 2009. Snapshots in another format are ignored.
