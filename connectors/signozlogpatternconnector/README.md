# Logs pattern connector

Ends a logs pipeline and starts a `logs/patterns` one. Each batch goes into an exporter's `sending_queue`; its consumers mine each log's `body_v2.message` (the body, or its `message` key when the body is a map) into this collector's Drain3 tree (`github.com/SigNoz/baseplate.go/drain3miner`) and send rows for `signozlogpatternexporter` to the next pipeline. Logs are not changed. Status: development.

- **Queue:** `sending_queue` and `retry_on_failure` with the same defaults as any exporter (1000 batches, 10 consumers, retries on). `timeout` is off by default, as in `failoverconnector`, so it doesn't cap the exporter's own timeout. The logs pipeline only enqueues, so mining and inserts don't hold it up.
- **Drops when full:** a batch that doesn't fit the queue is dropped. The connector never returns an error to the logs pipeline, so its other exporters' logs aren't redelivered. Queue metrics are the standard exporter ones (`otelcol_exporter_queue_size`, `otelcol_exporter_enqueue_failed_log_records`, …) with `exporter` set to the connector's ID.
- **Retries re-mine:** when the next pipeline fails, the batch is retried and mined again; patterns it already knows send no change rows.
- **Rows** (format in `pkg/logpattern`, one scope `signozlogpattern.out`, kind in the `kind` attribute):
  - `mapping`: one per log with a log ID: `log_id`, `fingerprint`, `pattern_id`, the pattern's template as the body, the log's timestamp.
  - `change`: one per pattern that is new or widens: `from_id` (0 when new), `pattern_id`, the template as the body, the time of the change as the timestamp.
- **Log ID:** set by `signozidgenerator` as `signoz.__internal__.log_id`. Logs without it get no mapping.
- **Resource fingerprint:** computed as the logs exporter computes `resource_fingerprint`.
- **Pattern ID:** 64-bit FNV-1a hash of the template. It changes when a pattern widens; the change row links the old ID to the new one.
- **Each collector mines on its own.** Collectors don't share patterns and a restart starts from an empty tree.
- **At most `max_tracked_patterns` patterns in memory (default 10,000):** the least recently used is dropped; if its logs come back, the pattern is learned again from scratch, so it can get a different template and ID, with no change row linking the two.

## Pipeline

```yaml
connectors:
  signozlogpattern:
    depth: 4
    sim_threshold: 0.4
    max_tracked_patterns: 10000   # least recently used patterns dropped beyond this; 0 keeps every pattern
    # sending_queue, retry_on_failure: exporter defaults; timeout: off
processors:
  signozidgenerator: {}
exporters:
  signozlogpatternexporter:
    dsn: tcp://localhost:9000
    database: signoz_logs
service:
  pipelines:
    logs:
      processors: [..., signozidgenerator, batch]
      exporters: [clickhouselogsexporter, ..., signozlogpattern]
    logs/patterns:
      receivers: [signozlogpattern]
      exporters: [signozlogpatternexporter]
```

## Metrics

Listed in `documentation.md`: `otelcol.signozlogpattern.lines`, `.pattern.changes{kind=new|widened}`, `.pattern.count`.
