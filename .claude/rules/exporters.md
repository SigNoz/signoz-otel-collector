---
paths:
  - "exporter/**"
---

# Exporters

Builds on [`components`](components.md).

## Config

- Expose `timeout`, `retry_on_failure` and `sending_queue`, with the `exporterhelper` and `configretry` defaults.

## Export

- Build with `exporterhelper.NewTraces`, `NewMetrics` or `NewLogs`. Never write your own queue, retry or batching.
- Pass the context to every network call: it carries `timeout`.
- Return `consumererror.NewPermanent` when the same data can never succeed. Any other error is retried.
- Don't add metrics for sent, failed or queued items: `exporterhelper` has them.

## Test

- Cover a failed write.

## README

- The introduction says where the data is written.
- **Configuration** links to `exporterhelper` for its settings.
