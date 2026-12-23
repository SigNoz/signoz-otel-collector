# Logs pattern exporter

Writes the rows `signozlogpatternconnector` emits (`mapping`, `change`) to ClickHouse. Status: development.

- Reads only the `signozlogpattern.out` scope (format in `pkg/logpattern`).
- Mappings go to `log_pattern_mappings`, in the 30-minute bucket of the log's timestamp.
- A widening (`change` with a `from_id`) goes to `log_pattern_evolutions`.
- Templates: each `mapping` carries its pattern's text as the body; a `log_pattern_templates` row is written for a pattern and bucket only when this exporter hasn't written one yet, tracked in a `pkg/timebucketedset` (as in `metadataexporter`) holding the pattern IDs of the last 3 buckets; a failed insert is written again. Repeats from restarts or other collectors collapse in `ReplacingMergeTree`.
- No queue of its own: it runs behind `signozlogpattern` (`signozlogpatternconnector`), which queues, mines, retries and drops when full.
- `timeout` (default 5s) bounds a push: the three inserts and the template and evolution retries.
- Inserts carry no settings of their own; set the insert mode in the `dsn` query, e.g. `?async_insert=1&wait_for_async_insert=1&async_insert_busy_timeout_ms=200` to join the inserts that arrive within 200ms into one part per shard. Without them the server default applies: sync on ClickHouse before 26.2, async from 26.2. The three inserts of a push run together.
- Templates and evolutions are retried 3 times, then dropped. A failed mapping insert returns an error, so the connector retries the batch and mines it again.

## Pipeline

```yaml
connectors:
  signozlogpattern: {}   # SigNoz/signoz-otel-collector#1047; miner settings + sending_queue, retry_on_failure
processors:
  signozidgenerator: {}
exporters:
  signozlogpatternexporter:
    dsn: tcp://localhost:9000?async_insert=1&wait_for_async_insert=1&async_insert_busy_timeout_ms=200
service:
  pipelines:
    logs:
      processors: [..., signozidgenerator, batch]
      exporters: [clickhouselogsexporter, ..., signozlogpattern]
    logs/patterns:
      receivers: [signozlogpattern]
      exporters: [signozlogpatternexporter]
```

## Tables

Written through the `distributed_` tables in `signoz_logs`:

- `log_pattern_mappings (ts_bucket_start, pattern_id, resource_fingerprint, timestamp, log_id)`
- `log_pattern_templates (ts_bucket_start, pattern_id, template)`
- `log_pattern_evolutions (from_id, to_id, timestamp)`: every widening from every collector

## Metrics

Listed in `documentation.md`: `otelcol.signozlogpatternexporter.rows{kind, result=written|failed}`, `.flush.duration`. The written-templates set adds `otelcol.timebucketedset.*` with `exporter=<id>`.
