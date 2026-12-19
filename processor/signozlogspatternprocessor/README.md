# Logs pattern processor

Mines each log's `body_v2.message` (the body, or its `message` key when the body is a map) into this collector's Drain3 tree (`github.com/SigNoz/baseplate.go/drain3miner`) and replaces the batch with rows for `signozlogspatternexporter`. Logs are not changed. Status: development.

- **Rows** (format in `pkg/logspattern`, one scope `signozlogspattern.out`, kind in the `kind` attribute):
  - `mapping`: one per log with a log ID: `log_id`, `fingerprint`, `instance_id`, `pattern_id`, the log's timestamp.
  - `change`: one per pattern that is new or widens: `instance_id`, `from_id` (0 when new), `pattern_id`, the template as the body, the time of the change as the timestamp.
  - `snapshot`: every `snapshot_interval`, the tree's state (`drain3miner` `State()`, JSON) as the body, with `instance_id` and the time it was taken.
- **Log ID:** set by `signozidgenerator` as `signoz.__internal__.log_id`. Logs without it get no mapping.
- **Resource fingerprint:** computed as the logs exporter computes `resource_fingerprint`.
- **Pattern ID:** 64-bit FNV-1a hash of the template. It changes when a pattern widens; the change row links the old ID to the new one.
- **Instance ID:** the collector's `service.instance.id` (a new UUID per process start unless configured), or a random UUID when it has none. A pattern's ID is the same on every collector; its changes form a chain per instance, so `from_id` is resolved with the mapping's `instance_id`.
- **Each collector mines on its own.** Collectors don't share patterns after they start.
- **Start state:** with `state` set, the processor loads the tree from that extension at start (`signozlogspatternstate` returns the newest snapshot any collector wrote). A failed read or no snapshot starts the tree empty; a missing extension fails the start.

## Pipeline

```yaml
connectors:
  signozforward/patterns: {}   # exporter defaults: sending_queue, timeout, retry_on_failure
processors:
  signozidgenerator: {}
  signozlogspatternprocessor:
    depth: 4
    sim_threshold: 0.4
    max_clusters: 0   # 0 keeps every pattern
    state: signozlogspatternstate
    snapshot_interval: 10m   # 0 sends no snapshots
extensions:
  signozlogspatternstate:
    dsn: tcp://localhost:9000
    database: signoz_logs
    lookback: 1h
exporters:
  signozlogspatternexporter:
    dsn: tcp://localhost:9000
    database: signoz_logs
service:
  extensions: [signozlogspatternstate]
  pipelines:
    logs:
      processors: [..., signozidgenerator, batch]
      exporters: [clickhouselogsexporter, ..., signozforward/patterns]
    logs/patterns:
      receivers: [signozforward/patterns]
      processors: [signozlogspatternprocessor]
      exporters: [signozlogspatternexporter]
```

## Metrics

Listed in `documentation.md`: `otelcol.signozlogspatternprocessor.lines`, `.pattern.changes{kind=new|widened}`, `.pattern.count`.
