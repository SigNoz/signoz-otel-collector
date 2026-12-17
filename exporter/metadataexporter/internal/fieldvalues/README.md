# Field keys

This package writes the field keys of logs and traces to
`signoz_metadata.field_keys_v2`. A field key is a field that a user can filter
or group by: its field context, its name and its data type.

The key list of a signal must be complete. A reader must be able to list every
field that the stored data has, with the name and the data type under which
the exporter of the signal stores it.

## Table

Migration 1003 of the schema migrator creates the table.

```sql
CREATE TABLE signoz_metadata.field_keys_v2
(
    signal          LowCardinality(String),
    source          LowCardinality(String),
    metric_name     LowCardinality(String),
    field_context   LowCardinality(String),
    field_name      LowCardinality(String),
    field_data_type LowCardinality(String),
    last_seen       DateTime CODEC(ZSTD(1))
)
ENGINE = ReplacingMergeTree(last_seen)
ORDER BY (signal, source, metric_name, field_context, field_name, field_data_type)
TTL last_seen + toIntervalDay(90)
```

- `signal` is `logs` or `traces`.
- `source` is a space inside the signal, from `field_values.source`. It is
  empty for the default space. A second exporter with `source: audit` in the
  pipeline of the audit logs keeps the audit keys apart from the log keys.
- `metric_name` is empty. It is in the sort key for the keys of metrics, which
  this package does not write yet.
- `last_seen` is the time of the insert. A key is written once per UTC day,
  so a key that is no longer seen expires after 90 days.
- The table has no partition. ReplacingMergeTree keeps one row for a key only
  inside a partition, and a key is written again each day.

A reader must group by the key columns, or use `FINAL`: before a merge, a key
has one row for each day and each collector that wrote it.

```sql
SELECT field_context, field_name, field_data_type
FROM signoz_metadata.distributed_field_keys_v2
WHERE signal = 'logs' AND source = ''
GROUP BY field_context, field_name, field_data_type
```

## Configuration

The writer is off by default, and runs only when the exporter itself is
enabled.

```yaml
exporters:
  metadataexporter:
    enabled: true
    field_values:
      enabled: true
      # Space inside the signal. Empty for the default space.
      source: ""
      # The server joins the inserts of this time into one part per shard.
      # 0 sends sync inserts.
      async_insert_busy_timeout: 1s
```

The section is named `field_values` because the same writer will also write
the values of the fields.

## Keys

### Logs

| Field context | Keys | Data type |
|---|---|---|
| `resource` | Resource attributes | `string` |
| `scope` | `scope_name`, `scope_version`, scope attributes | `string` |
| `log` | `severity_text` | `string` |
| `log` | `severity_number` | `int64` |
| `attribute` | Attributes of the log record | `string`, `bool`, `int64`, `float64` |
| `body` | Paths of a JSON body, when the JSON config is enabled | See below |

- The logs exporter stores resource and scope attributes as strings, so their
  keys are `string` whatever the type of the attribute.
- The logs exporter stores a map or a slice attribute of a record as one JSON
  string, so it is one `string` key.
- The paths of JSON bodies are the keys that the JSON writer puts in
  `signoz_metadata.field_keys`, with the same data types. An array has one
  key with the type of the array (`[]string`, `[]int64`, `[]float64`,
  `[]bool`, `[]json`, `[]dynamic`), and `message` is a `string` key. The
  limits of the JSON walk apply, so a path that the walk does not reach has
  no key.

### Traces

| Field context | Keys | Data type |
|---|---|---|
| `resource` | Resource attributes | `string` |
| `scope` | `scope.name`, `scope.version`, scope attributes | `string` |
| `span` | `name`, `kind_string`, `status_code_string`, `is_remote` | `string` |
| `span` | `kind`, `status_code` | `int64` |
| `span` | `has_error` | `bool` |
| `span` | Calculated fields, such as `http_method` and `response_status_code` | `string` |
| `attribute` | Attributes of the span | `string`, `bool`, `int64`, `float64` |
| `event` | `name`, attributes of the span events | `string` |

- The traces exporter stores a map attribute of a span as one attribute for
  each leaf, with a dotted name and the index for the items of a slice. The
  keys are the leaves.
- A span has the key of a calculated field only when it has a value for the
  field. `pkg/schema/traces` computes them for the traces exporter and for
  this package.

### Rules

- A key needs no value that can be stored. An attribute with an empty value,
  a long value or NaN has a key.
- The key list is a superset of the key tables of the exporters. The logs
  exporter leaves out keys that look random (`keycheck.IsRandomKey`), and the
  traces exporter leaves out a span attribute that is NaN. Both are keys here.
- A field with values of two types has two keys.

## Inserts

A push only records the keys of its records in memory. It does not wait for
ClickHouse, so the metadata never holds up the export of the data.

A loop inserts the keys that wait every 15 seconds, sooner when 65,536 keys
wait, and once more when the collector stops.

- **A key counts as written only after an insert that the server confirmed.**
  The insert waits for the distributed table and for the flush of the async
  insert. After a failed insert, the keys wait for the next flush.
- **A key is written once per UTC day.** At the start of a day, each key is
  written again at its next record.
- **The memory is bounded.** The writer remembers about one million written
  keys; past that, a key is written again in each flush in which it is seen.
  About four million keys can wait for an insert. A key that finds the list
  full is counted and waits for its next record.
- **The last flush at the stop of the collector has 5 seconds.**
- **A key is identified by a 64-bit hash** of its field context, name and
  data type. Two keys with the same hash would be written as one.

## Telemetry

`metadata.yaml` of the exporter declares the metrics. All have the attributes
`signal` and `source`.

| Metric | Meaning |
|---|---|
| `otelcol.metadataexporter.field_key.writes` | Rows written to `field_keys_v2` |
| `otelcol.metadataexporter.field_key.insert.errors` | Failed inserts of keys |
| `otelcol.metadataexporter.field_key.not_queued` | Keys seen while the list of waiting keys was full |
| `otelcol.metadataexporter.field_key.count` | Keys in memory, by `state`: `written` and `waiting` |
