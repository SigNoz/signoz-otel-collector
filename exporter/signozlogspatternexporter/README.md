# Logs patterns

Mines log bodies into Drain3 patterns (`github.com/SigNoz/baseplate.go/drain3miner`) and writes one `(log_id, pattern_id)` row per log. Logs are not changed. Status: development.

| Component | Type | Role |
|---|---|---|
| `signozforward` (SigNoz/signoz-otel-collector#1046) | connector (logs → logs) | Forwards each batch unchanged to the next pipeline with an exporter's `sending_queue`, `timeout` and `retry_on_failure` (same defaults), so the logs pipeline only enqueues. Batches that don't fit are dropped (`otelcol_exporter_enqueue_failed_log_records`); it never fails the logs pipeline. Not specific to patterns. |
| `signozlogspatternexporter` | exporter | Mines each log's `body_v2.message` (the body, or its `message` key when the body is a map) into this collector's tree and writes a mapping per log, a template per new or wider pattern, and an evolution (old → new ID) when a pattern widens. Has no queue of its own: a failed mapping insert returns an error, so the connector retries the batch; a failed template or evolution insert is retried 3 times, then its rows are dropped. |

- **Log ID:** set by `signozidgenerator` as `signoz.__internal__.log_id`, the same ID the logs exporter stores. Logs without it get no mapping.
- **Resource fingerprint:** computed as the logs exporter computes `resource_fingerprint`.
- **Pattern ID:** 64-bit FNV-1a hash of the template. It changes when a pattern widens; evolutions are kept one hop deep, so a filter on a pattern finds logs under its older IDs with one lookup.
- **Templates:** every pattern is written once per 30-minute bucket, again when it is new or widens, and for a late log's own bucket.
- **Each collector mines on its own.** Collectors don't share patterns and a restart starts from an empty tree, so the same line can get different patterns on different collectors.

## Pipeline

```yaml
connectors:
  signozforward/patterns: {}   # exporter defaults: sending_queue (1000 batches, 10 consumers), timeout, retry_on_failure
processors:
  signozidgenerator: {}
exporters:
  signozlogspatternexporter:
    dsn: tcp://localhost:9000
    database: signoz_logs
    depth: 4
    sim_threshold: 0.4
    max_clusters: 0   # 0 keeps every pattern
service:
  pipelines:
    logs:
      processors: [..., signozidgenerator, batch]
      exporters: [clickhouselogsexporter, ..., signozforward/patterns]
    logs/patterns:
      receivers: [signozforward/patterns]
      exporters: [signozlogspatternexporter]
```

## Tables

Written through the `distributed_` tables in `signoz_logs`:

- `log_pattern_mappings (ts_bucket_start, pattern_id, resource_fingerprint, timestamp, log_id)`
- `log_pattern_templates (ts_bucket_start, pattern_id, template)`
- `log_pattern_evolutions (from_id, to_id, window_id, kind)`, versioned by `window_id` (10 s of server time)

## Metrics

Exporter metrics are listed in its `documentation.md`:

- the connector's queue: the collector's `otelcol_exporter_queue_size`, `otelcol_exporter_queue_capacity`, `otelcol_exporter_enqueue_failed_log_records`, under the connector's ID
- `otelcol.signozlogspatternexporter.lines`, `.pattern.changes{kind=new|widened}`, `.pattern.count`, `.rows{kind, result=written|failed}`, `.flush.duration`
