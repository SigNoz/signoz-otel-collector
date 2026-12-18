# SigNoz forward connector

Forwards each traces, metrics or logs batch unchanged to the next pipeline through an exporter's `sending_queue`, `timeout` and `retry_on_failure`, with the same defaults as any exporter. The sending pipeline only enqueues, so slow work in the next pipeline doesn't hold it up. Status: development.

- Batches that don't fit the queue are dropped. The connector never returns an error to the sending pipeline, so its other exporters' data isn't redelivered.
- Capabilities come from the next pipeline: when it doesn't mutate data, the batch is shared, not copied.
- Queue metrics are the standard exporter metrics (`otelcol_exporter_queue_size`, `otelcol_exporter_enqueue_failed_{spans,metric_points,log_records}`, `otelcol_exporter_sent_{spans,metric_points,log_records}`, …) with `exporter` set to the connector's ID.

```yaml
connectors:
  signozforward/slow: {}   # exporter defaults: sending_queue (1000 batches, 10 consumers), timeout 5s, retry_on_failure
service:
  pipelines:
    logs:
      receivers: [otlp]
      exporters: [clickhouselogsexporter, signozforward/slow]
    logs/slow:
      receivers: [signozforward/slow]
      exporters: [<slow exporter>]
```
