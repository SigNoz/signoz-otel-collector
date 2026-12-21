# SigNoz signal to metrics connector

`signoz_signal_to_metrics` produces metrics from spans and log records. Each definition names one metric and says which spans or log records to measure, what number to take from each, and which attributes become labels.

"Which" and "what number" are written as programs: a program is a single expression over the fields of a span or log record, such as `kind_string == 'Server'` or `duration_nano / 1e6`. See [Programs](#programs).

The connector is an exporter of a traces or logs pipeline and a receiver of a metrics pipeline:

```yaml
connectors:
  signoz_signal_to_metrics:
    spans:
      - name: signoz.derived.checkout.request.duration
        unit: ns
        condition: resource['service.name'] == 'checkout' and kind_string == 'Server'
        attributes:
          - key: http.route
            optional: true
        histogram:
          value: duration_nano
          buckets: [1000000, 10000000, 100000000, 1000000000]
    logs:
      - name: signoz.derived.payments.failures
        condition: resource['service.name'] == 'payments' and severity_text == 'ERROR' and body contains 'payment failed'
        attributes:
          - key: reason
            optional: true
        include_resource_attributes:
          - key: deployment.environment
        sum:
          value: "1"

service:
  pipelines:
    traces:
      exporters: [signoz_signal_to_metrics]
    logs:
      exporters: [signoz_signal_to_metrics]
    metrics:
      receivers: [signoz_signal_to_metrics]
```

The first definition records the duration of every server span of `checkout` in a histogram, with one series per `http.route`. The second counts the error logs of `payments` that mention a failed payment, with one series per `reason`: a `sum` whose `value` is `"1"` adds 1 for every match, so it is a count.

## Configuration

`spans` and `logs` are lists of definitions. Either may be empty.

| Field | Required | Meaning |
|---|---|---|
| `name` | yes | Name of the metric. It starts with `signoz.derived.`; the rest is lowercase letters and digits in segments separated by `.` or `_`, starting with a letter. |
| `description`, `unit` | no | Set on the metric as given. |
| `condition` | no | A program that returns true for the spans or log records to measure. Left out, all are measured. |
| `attributes` | no | Attributes that become labels, each as `key` and `optional`. A span or log record that lacks a key is not measured, unless the entry has `optional: true`: then it is measured on a data point without that label. |
| `include_resource_attributes` | no | Resource attributes the metric's resource carries, each as `key`. Left out, it carries none. |
| `sum` | this or `histogram` | `value`, required: a program that returns the number to add. `"1"` counts the spans or log records that match. |
| `histogram` | this or `sum` | `value`, required: a program that returns the number to observe. `buckets`, optional: the bucket bounds, strictly increasing, by default 2, 4, 6, 8, 10, 50, 100, 200, 400, 800, 1000, 1400, 2000, 5000, 10000, 15000. |

A definition has exactly one of `sum` and `histogram`: that choice is the type of the metric.

A definition that is invalid, or whose program does not compile, fails the config.

## Programs

A program is one expression in the [expr](https://github.com/SigNoz/baseplate.go/tree/main/expr) language. It is compiled when the config loads and run once for every span or log record. A `condition` returns true or false; a `value` returns a number.

It is written with lowercase `and`, `or`, `not`, `in`, `contains` and `matches`, comparison and arithmetic operators, and casts such as `float(...)`:

```
resource['service.name'] == 'checkout' and duration_nano > 500000000
attributes['http.route'] in ['/pay', '/cart'] and not (name contains 'health')
attributes['retry.count'] != nil and float(attributes['retry.count']) >= 2
```

The names a program can read are the columns of the traces and logs tables, declared in [`programenv`](programenv/env.go). A name that is not listed is a compile error.

- Spans: `name`, `kind_string`, `duration_nano`, `status_code_string`, `trace_id`, `span_id`, `parent_span_id`, `trace_state`, the calculated columns (`has_error`, `response_status_code`, `http_url`, `http_method`, `http_host`, `db_name`, `db_operation`, `external_http_url`, `external_http_method`), `attributes['k']` and `resource['k']`.
- Logs: `body`, `severity_text`, `severity_number`, `trace_id`, `span_id`, `scope_name`, `attributes['k']` and `resource['k']`.

`attributes['k']` reads attribute `k` of the span or log record, and `resource['k']` reads attribute `k` of its resource. When the span, log record or resource has no such attribute, the result is `nil`:

- `attributes['k'] == nil` is true. This is how a program tests for a missing attribute.
- `==`, `!=`, `in` and `contains` accept it: `attributes['k'] == 'mysql'` is false and `attributes['k'] != 'mysql'` is true.
- Using it as a number fails: `attributes['k'] > 5` and `float(attributes['k'])` are errors on that span or log record. Guard them: `attributes['k'] != nil and float(attributes['k']) > 5`.

An integer `value` is read as int64 and a float as float64.

A program that fails on a span or log record, or a `value` that does not return a finite number, skips it for that definition. Each batch logs one warning per such definition, with the number skipped and the first error.

## Metrics produced

- Every batch of spans or log records gives its own data points, with delta temporality. A data point is the total of one metric for one set of label values in that batch. Label values are compared as strings: `200` and `"200"` are one value. A batch with nothing to measure sends nothing.
- Definitions with the same name, type, unit and description add to the same metric.
- A sum is monotonic: its `value` is expected never to be negative. A sum data point holds an integer until a float is added to it or the integer overflows, and a float from then on.
- Every data point carries `signoz.collector.id`: the collector's `service.instance.id`, or a random id when it has none.

## Origin

Started as a copy of the upstream [`signaltometrics`](https://github.com/open-telemetry/opentelemetry-collector-contrib/tree/706ba19f3c7773e7085225c2547e05ee89e9b8fa/connector/signaltometricsconnector) connector at v0.166.0, commit `706ba19f3c7773e7085225c2547e05ee89e9b8fa`.
