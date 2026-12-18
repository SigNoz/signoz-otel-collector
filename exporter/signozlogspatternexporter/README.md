# Logs pattern exporter

Writes the rows `signozlogspatternprocessor` emits (mappings, templates, evolutions) to ClickHouse. Status: development.

- Reads only the `signozlogspattern.out` scope (format in `pkg/logspattern`).
- No queue of its own: it runs behind `signozforward`, which queues, retries and drops when full.
- A failed mapping insert returns an error, so the connector retries the batch and the processor mines it again. A failed template or evolution insert is retried 3 times, then its rows are dropped.

## Pipeline

```yaml
connectors:
  signozforward/patterns: {}   # SigNoz/signoz-otel-collector#1046; exporter defaults: sending_queue, timeout, retry_on_failure
processors:
  signozidgenerator: {}
  signozlogspatternprocessor:
    depth: 4
    sim_threshold: 0.4
    max_clusters: 0   # 0 keeps every pattern
exporters:
  signozlogspatternexporter:
    dsn: tcp://localhost:9000
    database: signoz_logs
service:
  pipelines:
    logs:
      processors: [..., signozidgenerator, batch]
      exporters: [clickhouselogsexporter, ..., signozforward/patterns]
    logs/patterns:
      receivers: [signozforward/patterns]
      processors: [signozlogspatternprocessor]
      exporters: [signozlogspatternexporter]
```

## Tables

Written through the `distributed_` tables in `signoz_logs` (SigNoz/signoz-otel-collector#1038):

- `log_pattern_mappings (ts_bucket_start, pattern_id, resource_fingerprint, timestamp, log_id)`
- `log_pattern_templates (ts_bucket_start, pattern_id, template)`
- `log_pattern_evolutions (from_id, to_id, window_id, kind)`, versioned by `window_id`

## Metrics

Listed in `documentation.md`: `otelcol.signozlogspatternexporter.rows{kind, result=written|failed}`, `.flush.duration`.
