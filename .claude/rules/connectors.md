---
paths:
  - "connectors/**"
---

# Connectors

A connector is the exporter of one pipeline and the receiver of another. Builds on [`components`](components.md) and the upstream [connector docs](https://github.com/open-telemetry/opentelemetry-collector/blob/main/connector/README.md).

## Signals

- Register only the signal pairs the connector supports, each with its own stability in `metadata.yaml`, such as `logs_to_metrics`.
- The collector creates one instance per signal pair. Never assume that one instance sees every signal.

## Consume

- An error returned to the source pipeline can make it send the batch again, to its other exporters too. Return the next consumer's error, or drop the data on purpose, count it and document it.
- Slow work must not hold up the source pipeline. Queue it with `exporterhelper`, never with your own queue or retry, and leave `timeout` off so that it doesn't cap the next pipeline.
- Never touch data after passing it to the next consumer.

## State

- Put a limit on everything kept in memory between batches, and document what happens at the limit and on restart.
- `shutdown` sends what is still in memory to the next consumer before it returns.
- Aggregated metrics carry an attribute unique to the instance, so that two collectors never write the same series.

## Telemetry

- Don't count consumed or produced items: the collector does, as `otelcol.connector.consumed.items` and `otelcol.connector.produced.items`, behind the `telemetry.newPipelineTelemetry` feature gate.

## Test

- Use a `consumertest` sink as the next consumer.
- Cover each signal pair, a failing next consumer, and the flush on `shutdown`.

## README

- The introduction says what the connector emits, and what it keeps in memory.
- The **Configuration** example shows both pipelines: the connector under `exporters` in one and under `receivers` in the other.
