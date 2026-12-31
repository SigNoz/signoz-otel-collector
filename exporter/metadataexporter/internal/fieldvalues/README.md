# Field keys and field values

This package writes the field keys of logs, traces and metrics to
`signoz_metadata.field_keys_v2`. A field key is a field that a user can filter
or group by: its field context, its name and its data type.

It also writes the values of the fields to
`signoz_metadata.field_values_sets`: see "Resource values", "Record values"
and "Metrics" below.

A field with too many values has a row in
`signoz_metadata.field_days_over_limit`, which all collectors read: see
"Fields over their limit" below.

The key list of a signal must be complete. A reader must be able to list every
field that the stored data has, with the name and the data type under which
the exporter of the signal stores it.

## Table

Migration 1003 of the schema migrator creates the table. Migration 1007
gives the codec to each column of the three tables of this package that was
made with none.

```sql
CREATE TABLE signoz_metadata.field_keys_v2
(
    signal          LowCardinality(String) CODEC(ZSTD(1)),
    source          LowCardinality(String) CODEC(ZSTD(1)),
    metric_name     LowCardinality(String) CODEC(ZSTD(1)),
    field_context   LowCardinality(String) CODEC(ZSTD(1)),
    field_name      LowCardinality(String) CODEC(ZSTD(1)),
    field_data_type LowCardinality(String) CODEC(ZSTD(1)),
    last_seen       DateTime CODEC(ZSTD(1))
)
ENGINE = ReplacingMergeTree(last_seen)
ORDER BY (signal, source, metric_name, field_context, field_name, field_data_type)
TTL last_seen + toIntervalDay(90)
```

- `signal` is `logs`, `traces` or `metrics`.
- `source` is a space inside the signal, such as the audit logs. This package
  writes the default space only, so it is empty.
- `metric_name` is empty for logs and traces. A key of a metric has the name
  of the series: see "Metrics".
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

A read of the keys of a time range must compare the day of `last_seen`, and
not `last_seen` itself. A key that is seen all day has the time of its one
insert of the day, which can be before the start of the range:

```sql
SELECT field_context, field_name, field_data_type
FROM signoz_metadata.distributed_field_keys_v2
WHERE signal = 'logs' AND source = ''
  AND toDate(last_seen, 'UTC') >= toDate(toDateTime({start}, 'UTC'), 'UTC')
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
      # The size of the set of the ids of one UTC day, for metrics. The
      # smallest is 33554432 (32 MiB). See "Metrics".
      metrics_id_set_bytes: 268435456
      # That size for logs and for traces. See "Resource values" and
      # "Record values".
      logs_id_set_bytes: 33554432
      traces_id_set_bytes: 33554432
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
window on `first_seen`, and not on `last_seen`. A merge keeps one row for a
value of a resource in a week, with its last time. With the end on
`last_seen`, the read loses a value that is seen in the window and again
later in the week. With the end on `first_seen`, the read does not lose a
value of the window. It can give a value that was seen before and after the
window in the same week, and not in it:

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

A read with a filter and a window of the past has the end of the window in
the `WHERE` clause of the outer read and of each subquery, as
`AND first_seen < toDateTime({end}, 'UTC')`. Migration 1006 adds a minmax
index on `first_seen` for this read: the index leaves out the parts and the
granules with no row from before the end, such as the parts of the weeks
after the window. A part from before the migration has the index after its
next merge. A read with no filter uses the projection of the table.
The projection has `min(first_seen)` of a value and a day and not the
column, so that read keeps the `HAVING`.

- **A resource is written one time in a UTC day.** A set holds the ids of
  the resources that have rows in the day. A record of a known resource costs
  the hashes of its resource attributes and one lookup. A read must compare
  the day of `last_seen`, and not `last_seen` itself: a resource that sends
  all day has the time of its first push of the day. The projection also
  has the day and not the column, so it does not serve a read with a
  condition on `last_seen` itself.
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
- **A value that is not a value to filter on has no row:** an empty value,
  a value of ASCII white space only, a value with a line break, and a value
  of more than 256 bytes. Such a value is a part of the id, and the attribute
  still has its key.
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
  Go heap for the index of the set. The set holds two days. With the default
  size, a day holds at most 2.8 million ids in its 32 MiB outside the heap;
  past that, the set drops the oldest ids, and such a resource is written
  again at its next push. `logs_id_set_bytes` and `traces_id_set_bytes` give
  a signal a larger set. In a test, the index of a full day of the default
  size used 72 to 144 MiB of the Go heap.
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
  name. It keeps no value. It counts each value that changes the id, also a
  value with no row, and a map. A value is counted
  when its resource is new for the collector on the day, so a resource that
  was written ahead on the day before adds nothing. A signal counts at
  most 4,096 attribute names, which is 4 MiB; a later name is not counted and
  stays in the id. At most 4,096 names leave the id. Each collector counts
  alone, and a restart loses the counts. The attributes over their limit
  are shared between the collectors and kept over a restart: see "Fields
  over their limit".
- **The limit does not stop the values.** Each new value of an attribute
  over its limit is still written, so a push with a new value has an insert
  and waits for it. The ids of these values are in the same set as the ids
  of the resources, and take the same memory. An attribute with a new value
  in each record, such as a request id, fills the set (the metric
  `otelcol.timebucketedset.bucket.evictions`) and gives one row for each
  record. Do not enable the writer on such data.

## Record values

A set is the fields of one record with their values, apart from its
resource. The writer gives it an id, the `attrs_hash`, and writes one row for
each of its fields. Each row also has the `resource_hash` of the resource of
the record.

The pod `checkout-7f9c` sends many log records of two kinds: `GET /cart` and
`POST /cart`, both with the status 200. They are two sets, with three rows
each:

| `field_context` | `field_name` | `field_data_type` | `string_value` | `number_value` | `resource_hash` | `attrs_hash` |
|---|---|---|---|---|---|---|
| `attribute` | `http.method` | `string` | `GET` | 0 | 10741616911208802865 | 2561286809523540330 |
| `attribute` | `http.route` | `string` | `/cart` | 0 | 10741616911208802865 | 2561286809523540330 |
| `attribute` | `http.status` | `float64` | | 200 | 10741616911208802865 | 2561286809523540330 |
| `attribute` | `http.method` | `string` | `POST` | 0 | 10741616911208802865 | 8886857014765136525 |
| `attribute` | `http.route` | `string` | `/cart` | 0 | 10741616911208802865 | 8886857014765136525 |
| `attribute` | `http.status` | `float64` | | 200 | 10741616911208802865 | 8886857014765136525 |

The values of a record field are read as the values of a resource field,
with the context and the data type of its key. The values of a record field
for a filter on a resource field have the ids of the resources that match:

```sql
SELECT string_value
FROM signoz_metadata.distributed_field_values_sets
WHERE signal = 'logs' AND source = '' AND metric_name = ''
  AND field_name = 'http.method' AND field_context = 'attribute'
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

The values of a record field for a filter on another record field have the
sets that match. A set is of one resource, so the read compares both ids. It
compares one hash of the two: the set of the subquery then holds one number
for each set, and not a pair. Two sets with one hash would give the values
of a set that does not match, which 64 bits make improbable:

```sql
SELECT number_value
FROM signoz_metadata.distributed_field_values_sets
WHERE signal = 'logs' AND source = '' AND metric_name = ''
  AND field_name = 'http.status' AND field_context = 'attribute'
  AND field_data_type = 'float64'
  AND toDate(last_seen, 'UTC') >= toDate(toDateTime({start}, 'UTC'), 'UTC')
  AND cityHash64(resource_hash, attrs_hash) IN
  (
      SELECT cityHash64(resource_hash, attrs_hash)
      FROM signoz_metadata.distributed_field_values_sets
      WHERE signal = 'logs' AND source = '' AND metric_name = ''
        AND field_name = 'http.route' AND field_context = 'attribute'
        AND field_data_type = 'string' AND string_value = '/cart'
        AND toDate(last_seen, 'UTC') >= toDate(toDateTime({start}, 'UTC'), 'UTC')
  )
GROUP BY number_value
SETTINGS distributed_product_mode = 'local'
```

A filter on a resource field and on a record field has the condition of the
resource inside the subquery of the sets, and not beside it. A set of the
subquery is then of a resource that matches, so the outer read needs no
second condition:

```sql
SELECT number_value
FROM signoz_metadata.distributed_field_values_sets
WHERE signal = 'logs' AND source = '' AND metric_name = ''
  AND field_name = 'http.status' AND field_context = 'attribute'
  AND field_data_type = 'float64'
  AND toDate(last_seen, 'UTC') >= toDate(toDateTime({start}, 'UTC'), 'UTC')
  AND cityHash64(resource_hash, attrs_hash) IN
  (
      SELECT cityHash64(resource_hash, attrs_hash)
      FROM signoz_metadata.distributed_field_values_sets
      WHERE signal = 'logs' AND source = '' AND metric_name = ''
        AND field_name = 'http.route' AND field_context = 'attribute'
        AND field_data_type = 'string' AND string_value = '/cart'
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
  )
GROUP BY number_value
SETTINGS distributed_product_mode = 'local'
```

Five rules hold for each read of values:

- `GROUP BY` the value, and not `SELECT DISTINCT`. The projection serves a
  read with no filter only with `GROUP BY`: a `SELECT DISTINCT` reads the
  rows of the table. For a read with a filter, a `SELECT DISTINCT` with a
  limit and `optimize_distinct_in_order` stops early in the rows of the
  target field only. The subquery of the filter has no early stop, and it
  is most of the read when the filter value has many rows.
- A read with a limit has `ORDER BY` the value. Without it, two calls can
  give different values.
- `IN` with a subquery, and not a join. A `SEMI LEFT JOIN` on
  `resource_hash` reads the same rows and can take less time. It reads the
  value column for each row of the field, where `IN` reads that column only
  for the rows that match, and it takes more memory.
- No `DISTINCT` in a subquery of `IN`. The server makes a set of the result
  of the subquery.
- A subquery in its place, and not a `WITH` clause that the query names two
  times. The server runs such a clause one time for each place.

- **A set is written one time in a UTC day for its resource**, as a
  resource is: the same set of ids, the same lookup, and the same write
  ahead in the last hour of a day. A record of a known set costs the hashes
  of its fields and values, and one lookup.
- **The fields are those of the keys.** A row has the context, the name and
  the data type of the key of its field. For logs these are the fields of
  the scope, the severity, the attributes, and the paths of a JSON body. For
  traces these are the fields of the scope, the fields of the span itself
  with those that the traces exporter calculates, and the attributes. A
  number is in `number_value`, with an empty `string_value`. A bool is the
  string `true` or `false`. Each element of an array of a body that is not
  an object is a value of the key of the array, with the data type of the
  array. A path below an array of objects, such as `items[].sku`, has a
  value for each object of the array.
- **A field with no value that is stored is not a part of the set.** These
  are a string that a resource attribute has no row for (an empty string, a
  string of ASCII white space only, a string with a line break, a string of more
  than 256 bytes), NaN and the infinities, a map, a slice and bytes, the
  message of a body, and the key of an array of objects. Records that differ
  only in such fields have one set.
- **The scope fields have the name and the version of the scope.** A read
  of traces gives them for `scope.name` and `scope.version`. A read of logs
  gives them for `scope_name` and `scope_version`, and also for `name`,
  `scope.name`, `version` and `scope.version`. A scope attribute with one of
  these names is stored beside them, but a read by that name does not give
  it. So such an attribute has its key and no value.
- **A record must not have a name two times.** OTLP says that the keys of
  the attributes of a record are unique. A record that has a name two times
  has a row for each of the two values.
- **A field of a span event is not in a set.** Spans that differ only in
  their events have one set. Each `field = value` of an event is written
  one time in a day for its resource, with `in_hash = false` and the
  `attrs_hash` of the span that had it first.
- **A field with too many values leaves the sets.** Each value of a field
  in a set can make a new set, with a row for each field of the record. The
  writer counts the new values of each field in a UTC day. A field with
  more values than its limit is not a part of a set from then until the
  collector restarts. For logs and traces the limit is of the kind of the
  field, and the first line that fits gives it:

  | Field | Limit |
  |---|---|
  | A number, in each context | 64 |
  | Another field of a JSON body | 128 |
  | Another field of the span or of the log itself, such as the name of a span | 4,096 |
  | Another attribute of a record or of a scope | 1,024 |

  A number with many values is a measure, such as a duration or a size, and
  not a value that a user picks from a list. A body has more fields than the
  attributes of a record, and fewer of them are fields that a user filters
  on. Most reads filter on a field of the span or of the log itself.

  The store then keeps a sample of the field: the rows of new values in a
  day of one collector, at most one more than the limit, so that a reader
  can see that the values are not all. A sample row has `in_hash = false`
  and the ids of the record that had the value first. A read with a filter
  on such a field cannot be exact, and a read of its values does not give
  all of them. The sign for a reader is a row of the field with
  `in_hash = false`. For a body field that sign has a second cause, the
  next rule, and there the values of the field are all in the rows.
- **A body with more than 32 values in a set has no field in the set.**
  Each value of a body field in a set can make a new set, with a row for
  each field of the record, and a body can have hundreds of fields. The
  writer counts the values of body fields that the set of a record would
  have. Above 32, each body field of that record is out of its set: a part
  of them in the set would depend on the order of the fields in the body.
  The count is of the body fields that are still in the sets. When enough
  fields of a large body pass their limits, the count of its records is 32
  or less, and the other body fields are in the set from then.
  Each `field = value` of such a body is written one time in a day for its
  resource, with `in_hash = false` and the `attrs_hash` of the record that
  had it first, as a field of a span event is. Such a record keeps what a
  filter on a resource gives. It loses the relation between its body fields
  and its other fields: a read with a filter on one of its body fields gives
  the values of the first record that had the value, and not of each record
  that has it.
- **The count is an estimate, and it is of one collector.** It is a
  HyperLogLog count with an error of about 6.5%, in 256 bytes for each
  field. A signal counts the first 16,384 fields that it sees after a start,
  which is 4 MiB. A later field has its key and no values. Each collector
  counts alone, and a restart loses the counts. The fields over their limit
  are shared between the collectors and kept over a restart: see "Fields
  over their limit".
- **A resource has a limit of sets.** The fields of a resource can have
  more combinations of values than a store can hold. After 16,384 new sets
  of a resource in a UTC day, the writer makes no new set for it. Each
  `field = value` of its records is then written one time for the resource,
  with `in_hash = false` and the `attrs_hash` 1, which is the overflow set
  of the resource. The counts are in a table with 65,536 places, which is
  256 KiB. Resources with the same place share a count and reach the limit
  sooner.
- **The ids of the sets are in the set of the ids of the resources.** With
  the default size it holds 2.8 million ids for a day: those of the
  resources, of the sets, and of the pairs that are not in a set. When it is
  full it drops its oldest ids (the metric
  `otelcol.timebucketedset.bucket.evictions`). A set with a dropped id is
  written one more time, and it takes one more place of the limit of its
  resource. A signal with more ids in a day needs a larger
  `logs_id_set_bytes` or `traces_id_set_bytes`. For metrics, see "Metrics".
- **The limits are not measured on the data of a tenant.** They are
  constants of this package.
- **The insert is the insert of the resources.** A push inserts its new
  resources and its new sets together and waits for the server. After a
  start of the collector most sets are new, so most pushes have an insert
  until the sets of the day are written. A push with more than 131,072 new
  rows inserts them in parts, so that it does not hold all of them at one
  time. In the 15 seconds after a failed insert, a push records its keys
  only.

## Metrics

A gauge `http.server.active_requests` of the resource
`service.name = checkout`, with one series that has the label
`http.method = GET`, gives these rows:

| `metric_name` | `field_context` | `field_name` | `string_value` | `attrs_hash` | `in_hash` |
|---|---|---|---|---|---|
| empty | `resource` | `service.name` | `checkout` | 0 | true |
| empty | `metric` | `__name__` | `http.server.active_requests` | 0 | false |
| `http.server.active_requests` | `resource` | `service.name` | `checkout` | 0 | false |
| `http.server.active_requests` | `attribute` | `http.method` | `GET` | the id of the series | true |

The rows of the resource are those of "Resource values", with the signal
`metrics`. The second row says that the resource has the metric. The third
says that the metric has the value `checkout` of `service.name`. The fourth
is a row of the series: a series is a set as in "Record values", and its
fields are its labels.

The keys of the metric, in `field_keys_v2`:

```sql
SELECT field_context, field_name
FROM signoz_metadata.distributed_field_keys_v2
WHERE signal = 'metrics' AND source = '' AND metric_name = 'http.server.active_requests'
GROUP BY field_context, field_name
```

The values of a label of the metric, for the series that have
`http.status_code = 500`:

```sql
SELECT string_value
FROM signoz_metadata.distributed_field_values_sets
WHERE signal = 'metrics' AND source = ''
  AND field_name = 'http.method' AND metric_name = 'http.server.active_requests'
  AND field_context = 'attribute'
  AND cityHash64(resource_hash, attrs_hash) IN
  (
      SELECT cityHash64(resource_hash, attrs_hash) FROM signoz_metadata.distributed_field_values_sets
      WHERE signal = 'metrics' AND source = ''
        AND field_name = 'http.status_code' AND metric_name = 'http.server.active_requests'
        AND field_context = 'attribute' AND string_value = '500'
  )
GROUP BY string_value
SETTINGS distributed_product_mode = 'local'
```

The values of a resource attribute for one metric are the read of a label,
with the context `resource`:

```sql
SELECT string_value
FROM signoz_metadata.distributed_field_values_sets
WHERE signal = 'metrics' AND source = ''
  AND field_name = 'k8s.namespace.name' AND metric_name = 'http.server.active_requests'
  AND field_context = 'resource'
GROUP BY string_value
```

That read is complete only when the attribute has no row for the metric in
`field_days_over_limit` on a day of the read:

```sql
SELECT count() > 0
FROM signoz_metadata.distributed_field_days_over_limit
WHERE signal = 'metrics' AND source = ''
  AND field_name = 'k8s.namespace.name' AND metric_name = 'http.server.active_requests'
  AND field_context = 'resource' AND day >= '2026-11-24'
```

With such a row the reader goes through the resources that have the metric:

```sql
SELECT string_value
FROM signoz_metadata.distributed_field_values_sets
WHERE signal = 'metrics' AND source = '' AND metric_name = ''
  AND field_name = 'k8s.namespace.name' AND field_context = 'resource'
  AND resource_hash IN
  (
      SELECT resource_hash FROM signoz_metadata.distributed_field_values_sets
      WHERE signal = 'metrics' AND source = '' AND metric_name = ''
        AND field_name = '__name__' AND field_context = 'metric'
        AND string_value = 'http.server.active_requests'
  )
GROUP BY string_value
SETTINGS distributed_product_mode = 'local'
```

- **The metric name is the name of the stored series.** The metrics
  exporter stores a gauge or a sum under the name of the metric. It stores
  a histogram as the series `.count`, `.sum`, `.min`, `.max` and `.bucket`,
  an exponential histogram without `.bucket`, and a summary as `.count`,
  `.sum` and `.quantile`. Each of these names is a metric here, with its
  own keys, rows and counts, because a reader asks with the stored name.
  A point with no sum, minimum or maximum has no rows for that part, and a
  summary point with no quantiles has no rows for `.quantile`.
- **A label is an attribute of the scope or of the data point.** Its
  context is `scope` or `attribute`, and its data type is `string`: the
  metrics exporter stores each label as a string. The name and the version
  of the scope are not labels here. The metrics exporter stores them under
  names that start with `__`, which a reader does not list.
- **A name has one value for a series.** The metrics exporter stores the
  labels of a series as one map, and a filter reads that map. In it, an
  attribute of the resource takes the place of an attribute of the scope
  with its name, and that of the scope the place of one of the point. An
  attribute whose place is taken has no key and no value here, and is not
  in the hash of the set. The same holds for an attribute with the name
  `__name__`, also when it is an attribute of the resource: the metrics
  exporter stores the name of the metric under that name.
- **A point that the metrics exporter does not store has no rows:** a
  point with a value, a sum, a minimum, a maximum or a quantile that is not
  a number, and an exponential histogram that is not delta. The metrics
  exporter stores an exponential histogram only when its own setting
  `enable_exp_hist` is on. This writer does not have that setting, and
  writes the rows of each delta exponential histogram.
- **The keys of a metric have the attributes of its resources.** A read of
  the keys of one metric then needs one table. A key of a metric has no row
  without the metric name.
- **`le` and `quantile` are labels where the metrics exporter stores an
  attribute with that name:** on a gauge, a sum, and the `.count`, `.sum`,
  `.min` and `.max` series of a histogram. The exporter sets `le` itself on
  each series of `.bucket` and `quantile` on each series of `.quantile`, in
  place of such an attribute of the point. There the label is not in the
  hash of a set, which would be a set for each bound. An attribute of the
  scope or of the resource with that name takes the place of the label of
  the exporter, as it does for each attribute of a point, and the rows have
  its value.
- **`quantile` of a `.quantile` series has its key and its values, one row
  for a metric and a quantile.** The row has no set, `in_hash` is false, and
  it has the `resource_hash` of the first resource that had the quantile.
  The writer reads the quantiles of the first point of a resource for the
  metric in a day, at the moment of the row of `__name__`. A quantile that
  only a later point has is written with the next resource or day. A read
  with a filter on `quantile` must not use the `resource_hash` of these
  rows: it is of one resource, and each series of the metric has each
  quantile.
- **`le` of a `.bucket` series has no key and no value.** A reader of
  buckets uses all of them, and the rows would need a walk of the bounds of
  each point. A reader that needs the key has it from the name of the
  series.
- **A series with no labels has no set and no id.** Its metric has the row
  of `__name__` and the rows of the resource attributes only.
- **The row of `__name__` has the context `metric`, no metric name and no
  set,** and it is written one time in a UTC day for a metric and a
  resource. A read finds with it the resources of a metric and the metrics
  of a resource. `__name__` is the name under which the metrics exporter
  stores the name of a metric, and it has no key. The table can also have
  rows of `__name__` with the context `resource`, from a writer of an
  earlier version. They are kept for 30 days, and a read of a range that
  has them must take both contexts.
- **The values of a resource attribute are written with the name of each
  metric.** When the writer writes the row of `__name__` of a resource, it
  also writes each value of an attribute of that resource that the metric
  has no row of in the day. The row has the context `resource`, the name of
  the metric, no set, and `in_hash` is false. Its `resource_hash` is that
  of the first resource that had the value, so 3 pods of `checkout` give
  one row of `service.name` for a metric and 3 rows of `k8s.pod.name`. A
  read with a filter on a resource must use the rows with no metric name.
- **A reader finds each value of a resource attribute for a metric in
  these rows, or a row of the day in `field_days_over_limit`.** With that
  row the reader uses the read through `__name__`, which is complete at the
  cost of a join. The reader looks for the row from the day before the
  start of its range: an attribute that is out of the id stays out until
  the collector restarts, and the row of a day is written with the first
  push of a resource with the attribute for the metric, so the first
  minutes of a day can have values and not yet the row. The rows of the
  resource itself are not changed by any
  rule here: the limit of 100,000 of "Resource values" is the only one that
  takes a value away.
- **A resource attribute has one limit: 100,000 new values in a UTC day on
  one collector,** as in "Resource values". A row with the name of a metric
  costs one row and one id for each metric that has the value, and no set,
  so this limit is not the limit of a label. Under it, each value of the
  attribute has its row for each metric. Past it, the attribute leaves the
  id of a resource, and it has no rows with the name of a metric: a new
  value of it makes no new resource, and only a new resource of a metric
  writes these rows. The collector then writes a row in
  `field_days_over_limit` for each metric and each day on which a resource
  with the attribute has the metric. It makes the check at each push, and
  not only for a resource that is new for the metric: without the
  attribute, a resource can have the id of one that the metric has already.
  When it writes a resource ahead for the metric, in the last hour of a
  day, it also writes the row of the next day. `service.name` has no
  limit. The rows need no
  count for a metric: an attribute that the collector does not count stays
  in the id, so each of its values has its row.
- **A label has two limits, for one metric in a UTC day on one collector.**
  Past 5,000 new values the label leaves the hash of the sets, as a field
  of a record does: each value in the hash is a set with a row for each
  label of the series. Its values are still written, with `in_hash` false,
  up to 100,000 new pairs of a resource and a value in a day. That is the
  limit of a resource attribute: a label often names what a resource
  attribute names, such as the pod or the host of a Prometheus exporter.
  A value of a label that is out of the hash is not written ahead for the
  next day, as a sample is of the values of one day. So such a label has
  all its rows of a day written again from 00:00 UTC, at the first push of
  each of its series. The count has an error of about 13%, in 64 bytes for
  each label of a metric, so a label can leave the hash between about 4,350
  and 5,650 values. The writer counts the first 131,072 of them that it
  sees after a start. A later label has its key and no values. One day of an internal
  cluster with 7,144 stored metric names has 1,423 labels and 225,878 keys:
  most keys of a metric are the attributes of its resources.
- **The limit of sets is for each metric of a resource:** 16,384 new
  series in a UTC day. One resource can have all the series of a metric, as
  a Prometheus exporter does.
- **A series with five labels gives five rows and one id in a day.** In
  one hour of nine metrics of that cluster, 374,925 series gave 911,580
  rows.
- **An id with no room in the set of ids is left out.** A series comes
  again at each interval of its metric. If the set dropped its id, its
  rows would be written again at each push. So the writer counts the ids
  of a day: one for each resource, one for each metric of a resource, one
  for each value of a resource attribute of a metric, one for each
  quantile of a summary, one for each row of a metric in
  `field_days_over_limit`, and one for each series with labels. The set of metrics has `metrics_id_set_bytes` for a
  day, 256 MiB by default, which is the size of one bucket of the set of
  series of the metrics exporter. An id takes 12 bytes of it, so it holds
  22.3 million ids. Past four fifths of that, which is 17.9 million ids,
  nothing that is new has rows until the next UTC day, but the resources
  and the keys. The writer logs a warning.
- **What a reader sees past that bound.** A series that is new has no label
  values. A resource that is new for a metric has no row of `__name__` and
  no rows with the name of the metric, so both reads of the values of a
  resource attribute for that metric miss the values that only this
  resource has. No row says so. The signs are the warning of the collector,
  and the ids in memory (`otelcol.timebucketedset.id.count`) near the bound.
  A metric that is new then also has no row of the day in
  `field_days_over_limit` for an attribute that is out of the id.
  The fix is a larger `metrics_id_set_bytes`: an attribute with a value for
  each pod takes one id for each pod and metric, so a collector with many
  pods needs more than the default. The ids of resources have no
  bound: when they fill the set, it drops its oldest ids, and those rows
  are written again.
- **The memory of the set grows with its ids:** about 50 bytes for each id,
  as in "Resource values". A day at the bound of the default size is about
  0.8 GiB, and the set holds two days. The memory for all ids of a day is
  50 bytes times the count of ids above.

## Fields over their limit

`signoz_metadata.field_days_over_limit` (migration 1005) has one row for a
field and a UTC day on which a collector counted more values of the field
than its limit:

| Column | Example |
|---|---|
| `signal` | `logs` |
| `source` | empty |
| `metric_name` | empty, or the name of the series for a label or a resource attribute of a metric |
| `field_context` | `attribute` |
| `field_name` | `user.id` |
| `field_data_type` | `string` |
| `day` | `2026-11-24` |

The row has the key of the field, so `user.id` as a string and `user.id` as
a number are two fields. The table is a `ReplacingMergeTree` with all
columns in its sort key: the rows of two collectors for one field and day
are one row. A row is kept for 30 days, as a row of `field_values_sets`
is, so each day of the stored values has its rows.

Three collectors A, B and C, and `user.id` with a limit of 1,024 values:

1. At 12:00 the count of A passes 1,024. A takes `user.id` out of its sets
   and inserts the row of the day.
2. B has counted 300 values. At its next read B finds the row and takes
   `user.id` out of its sets, with no count of its own.
3. C starts on the next day. It reads the rows before its first push, so
   its first set has no `user.id`.
4. On each later day on which a collector writes a full sample of
   `user.id`, that collector inserts the row of the day.

- **A row of a resource attribute with a metric name is for a reader.** It
  says that the rows with the name of that metric do not have all values of
  the attribute for the day: see "Metrics". No collector changes what it
  writes because of it. Only a row with no metric name takes the attribute
  out of the id of a resource.
- **The collector writes a row when its own count passes the limit.** For
  a field that is out already, the count is of the rows that the collector
  writes for it in the day: a record field or a label has more sample
  values than its limit, or a resource attribute has more new values than
  its limit. A resource attribute that is out of the id has, for each
  metric, the row of each day on which a resource with the attribute has
  the metric. The insert is not
  on the path of a push: it is with the next read of the rows, at most 5
  minutes later, and at the stop of the collector. After a failed insert
  the row waits for the next interval. A collector that ends with no stop
  loses the row, and the field is counted from zero after the start.
- **Each collector reads the rows at its start and then every 5 minutes.**
  The first read after the start comes after a random time, so the
  collectors of a deployment do not read together. The read is one query on
  the sort key of this table. It does not read `field_values_sets`. The
  start waits at most 5 seconds for the read. After a failed read the
  collector has its own counts only.
- **A collector writes no more sample of a day for a field of logs or
  traces with a row of that day.** The row says that the collectors have
  the limit of values of the field for the day: in their sets on the day on
  which the field passes its limit, and in a full sample on a later day.
  The count of a sample is in the memory of one collector, so without this
  rule each collector, and each start of one, adds a sample of the field
  for the same day. A collector applies the rule at each read of the rows.
  The collector with the full sample inserts the row at its next interval,
  and each other collector reads the row at its own next interval. So a
  field that fills its sample in less than two intervals still has a sample
  from each collector that runs. The rule stops the sample of a collector
  that starts later in the day. A label of a metric keeps its sample: its
  row of the day is written when it leaves the hash, long before its sample
  is full.
- **A row takes the field out for 7 days on a collector that starts.** The
  day of the row is the first of the 7. A field such as a request id has a
  row for each day, so it is never counted from zero. A field that is over
  its limit only on the work days of a week stays out over the other days.
- **A running collector never brings a field back.** The ids that it wrote
  ahead for the next day have the field out. A field comes back when a
  collector starts and no row of the last 7 days has the field. Until all
  collectors have started again, some have the field in their sets and
  some do not, and a set of one record has two ids.
- **The limit is still the count of one collector.** No read adds the
  values that two collectors have of one field. A field with values that
  no collector has more than the limit of stays in the sets on all of them.
- **A missing table does not stop the writer.** The read and the insert
  fail with a warning, and each collector counts alone.
