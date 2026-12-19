# Field keys and field values

This package writes the field keys of logs and traces to
`signoz_metadata.field_keys_v2`. A field key is a field that a user can filter
or group by: its field context, its name and its data type.

It also writes the values of the resource fields of logs and traces to
`signoz_metadata.field_values_sets`: see "Resource values" below. The values
of the other fields are not written yet.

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
- `source` is a space inside the signal, such as the audit logs. This package
  writes the default space only, so it is empty.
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
      # The server joins the inserts of this time into one part per shard.
      # 0 sends sync inserts.
      async_insert_busy_timeout: 1s
```

The section is named `field_values` because the same writer writes the keys
and the values of the fields.

## Keys

### Logs

| Field context | Keys | Data type |
|---|---|---|
| `resource` | Resource attributes | `string` |
| `scope` | `scope_name`, `scope_version`, scope attributes | `string` |
| `log` | `severity_text` | `string` |
| `log` | `severity_number` | `int64` |
| `attribute` | Attributes of the log record | `string`, `bool`, `float64` |
| `body` | Paths of a JSON body, when the JSON config is enabled | See below |

- The logs exporter stores resource and scope attributes as strings, so their
  keys are `string` whatever the type of the attribute.
- An int attribute and a double attribute are both `float64`: the logs and
  traces exporters store the two in one `Float64` column.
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
| `attribute` | Attributes of the span | `string`, `bool`, `float64` |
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

## Inserts of keys

A push only records the keys of its records in memory. For the keys it does
not wait for ClickHouse, so the metadata never holds up the export of the
data.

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
  full waits for its next record, and the writer logs a warning.
- **The last flush at the stop of the collector has 5 seconds.**
- **A key is identified by a 64-bit hash** of its field context, name and
  data type. Two keys with the same hash would be written as one.

## Resource values

A resource is one set of resource attributes, such as one pod. The writer
gives it an id, the `resource_hash`, and writes one row for each of its
attributes to `signoz_metadata.field_values_sets` (migration 1004).

A pod `checkout-7f9c` of the service `checkout` has two rows:

| `field_context` | `field_name` | `string_value` | `resource_hash` |
|---|---|---|---|
| `resource` | `service.name` | `checkout` | 10741616911208802865 |
| `resource` | `k8s.pod.name` | `checkout-7f9c` | 10741616911208802865 |

The rows answer two reads. The values of a resource field:

```sql
SELECT string_value
FROM signoz_metadata.distributed_field_values_sets
WHERE signal = 'logs' AND source = '' AND metric_name = ''
  AND field_name = 'k8s.pod.name' AND field_context = 'resource'
  AND field_data_type = 'string'
  AND toDate(last_seen, 'UTC') >= toDate(toDateTime({start}, 'UTC'), 'UTC')
GROUP BY string_value
```

The values of a resource field in a window of the past have the end of the
window on `first_seen`. The read does not lose a value of the window. It can
give a value that was seen before and after the window in the same week, and
not in it:

```sql
SELECT string_value
FROM signoz_metadata.distributed_field_values_sets
WHERE signal = 'logs' AND source = '' AND metric_name = ''
  AND field_name = 'k8s.pod.name' AND field_context = 'resource'
  AND field_data_type = 'string'
  AND toDate(last_seen, 'UTC') >= toDate(toDateTime({start}, 'UTC'), 'UTC')
GROUP BY string_value
HAVING min(first_seen) < toDateTime({end}, 'UTC')
```

The values of a resource field for a filter on another resource field. The
filter gives the ids of the resources that match, and the read keeps the rows
of the target field with those ids:

```sql
SELECT string_value
FROM signoz_metadata.distributed_field_values_sets
WHERE signal = 'logs' AND source = '' AND metric_name = ''
  AND field_name = 'k8s.pod.name' AND field_context = 'resource'
  AND field_data_type = 'string'
  AND toDate(last_seen, 'UTC') >= toDate(toDateTime({start}, 'UTC'), 'UTC')
  AND resource_hash IN
  (
      SELECT resource_hash
      FROM signoz_metadata.distributed_field_values_sets
      WHERE signal = 'logs' AND source = '' AND metric_name = ''
        AND field_name = 'service.name' AND field_context = 'resource'
        AND field_data_type = 'string' AND string_value = 'checkout'
        AND toDate(last_seen, 'UTC') >= toDate(toDateTime({start}, 'UTC'), 'UTC')
  )
GROUP BY string_value
SETTINGS distributed_product_mode = 'local'
```

All rows of a resource are on one shard, so the subquery runs on each shard
alone.

- **A resource is written one time in a UTC day.** A set holds the ids of
  the resources that have rows in the day. A record of a known resource costs
  the hashes of its resource attributes and one lookup. A read must compare
  the day of `last_seen`, and not `last_seen` itself: a resource that sends
  all day has the time of its first push of the day.
- **A resource that sends in the last hour of a day is also written for the
  next day**, with 00:00 UTC of the next day as its time. Each resource has
  its own moment in that hour, so the collectors do not write all resources
  in the first push after 00:00. A resource that stops in that hour is in the
  reads of the next day.
- **The id is the hash in the resource fingerprint of the logs and traces
  exporters.** Those exporters store the fingerprint of a resource as
  `<labels>;hash=<number>` in the tables of the signal and in
  `logs_v2_resource` and `traces_v3_resource`. `resource_hash` is that
  number (`fingerprint.FingerprintHash`), so the rows of a resource here and
  there have the same number. The hash has all attributes of the resource,
  in any order. A resource with one more attribute, or with another value,
  is another resource. This holds while no attribute is over its limit of
  values (below).
- **The values are those that the exporter of the signal stores.** Both
  exporters store each resource attribute as a string. The traces exporter
  stores a map attribute as one attribute for each leaf.
- **An empty value and a value of more than 256 bytes have no row.** They
  are a part of the id, and the attribute still has its key.
- **A name that a resource has two times has one row.** The id and the
  exporters of the signals keep the last value of such a name, and the row
  is of that value.
- **The insert is on the path of a push, and the push waits for it.** The
  collector keeps no values in memory between pushes. A push has rows only
  for a resource that is new in the day, so most pushes have no insert. The
  insert is async and waits for the flush and for the distributed table, as
  the insert of keys does, so the wait is about the busy timeout. It runs
  beside the other writes of the push. After a restart of the collector each
  push waits, until each resource has sent one time.
- **A resource counts as written only when the server has its rows.** After
  a failed insert no values are inserted for 15 seconds, and the pushes of
  that time keep nothing. The next push of a resource after that writes it.
  The 15 seconds start when the insert fails. An insert ends after 30
  seconds, or after the `timeout` of the exporter when that is shorter.
- **The times of a row are the time of the collector** at the push, as for a
  key, and not the times of the records. A record of 23:50 that the collector
  exports at 00:05 gives a row of the new day.
- **The memory is bounded.** A resource takes about 50 bytes for each day
  that the set holds: 12 bytes outside the Go heap, and about 36 bytes of the
  Go heap for the index of the set. The set holds two days. A day holds at
  most 2.8 million resources in its 32 MiB outside the heap; past that, the
  set drops the oldest ids, and such a resource is written again at its next
  push. In a test, the index of a full day used 72 to 144 MiB of the Go heap.
- **The set has its own metrics** (`otelcol.timebucketedset.*`, with the
  exporter and the signal): the ids in memory, the memory in use and its
  limit, the buckets and their evictions, and the answers of the lookups.
- **An attribute with too many values leaves the id.** The id has each
  attribute, so an attribute with a new value for each process or request
  makes each of them a new resource, with one row for each of its
  attributes. The writer counts the new values of each attribute in the UTC
  day. An attribute with more than 100,000 new values in a day is not in the
  id from then on, until the collector restarts. The id is then the
  fingerprint hash of the other attributes, and is not the hash that the
  logs and traces exporters store. Each value of the attribute is one row
  with `in_hash = false` and that id. `service.name` has no limit, because
  most reads filter on it.

  When an attribute leaves the id, each resource gets a new id and is
  written one more time. An attribute does not come back on a later day:
  the ids that were written ahead for that day would then not be its ids,
  and each resource would be written at 00:00 UTC.

  With `k8s.pod.name` over its limit, the pod `checkout-7f9c` of the example
  has these rows:

  | `field_name` | `string_value` | `resource_hash` | `in_hash` |
  |---|---|---|---|
  | `service.name` | `checkout` | 15317909649950033199 | true |
  | `k8s.pod.name` | `checkout-7f9c` | 15317909649950033199 | false |

  The two reads above do not change. The pods of a service are the rows of
  `k8s.pod.name` with the ids of the service. Two attributes that are both
  out of the id are related only through the other attributes: the read
  gives each value of the one that has the id of the other.
- **The count is an estimate, and it is of one collector.** It is a
  HyperLogLog count with an error of about 3%, in one KiB for each attribute
  name. It keeps no value. It counts each value that changes the id, also an
  empty value, a value of more than 256 bytes, and a map. A value is counted
  when its resource is new for the collector on the day, so a resource that
  was written ahead on the day before adds nothing. A signal counts at
  most 4,096 attribute names, which is 4 MiB; a later name is not counted and
  stays in the id. At most 4,096 names leave the id. A restart of the collector loses the counts, and each
  collector counts alone, so each collector writes up to 100,000 values of
  an attribute as full resources before the attribute leaves the id.
- **The limit does not stop the values.** Each new value of an attribute
  over its limit is still written, so a push with a new value has an insert
  and waits for it. The ids of these values are in the same set as the ids
  of the resources, and take the same memory. An attribute with a new value
  in each record, such as a request id, fills the set (the metric
  `otelcol.timebucketedset.bucket.evictions`) and gives one row for each
  record. Do not enable the writer on such data.
