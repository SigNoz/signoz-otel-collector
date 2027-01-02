# Reading field keys and field values

The writer of this package stores the fields of logs, traces and metrics, and the values of those fields, in three tables of `signoz_metadata`. How it writes them is in [README.md](README.md). This document explains what the rows mean, how to read them, and how to know that an answer is not complete.

Terms used below:

- **Field key**: the field context, the name and the data type of a field.
- **Resource**: one set of resource attributes, such as one pod. Its id is the `resource_hash`.
- **Set**: the fields of one record with their values, apart from its resource. Its id is the `attrs_hash`. For metrics, a set is the labels of one series of one metric: the attributes of its scope and of its data point. The attributes of the resource are not in it.
- **In the hash**: a field whose value is a part of the id of its resource or of its set. A row of such a field has `in_hash = true`.

## What do the rows look like?

| Table | A row is |
| --- | --- |
| `field_keys_v2` | A field key. |
| `field_values_sets` | A value of a field, with the id of its resource and of its set. |
| `field_days_over_limit` | A field and a UTC day on which a collector counted more values of the field than its limit. |

The key columns are the same in the three tables:

| Column | Value |
| --- | --- |
| `signal` | `logs`, `traces` or `metrics`. |
| `source` | A space inside the signal, such as the audit logs. This package writes the default space only, so it is empty. |
| `metric_name` | Empty for logs and traces. For metrics, the name of the stored series, such as `http.server.duration.bucket`. |
| `field_context`, `field_name`, `field_data_type` | The key of the field. |

`field_values_sets` also has the value and the ids. A number is in `number_value`, with an empty `string_value`. A bool is the string `true` or `false`. `first_seen` and `last_seen` are times of the collector, and not of the records.

Example. A pod `checkout-7f9c` of the service `checkout` is one resource, with one row for each attribute:

| `field_context` | `field_name` | `string_value` | `resource_hash` |
|---|---|---|---|
| `resource` | `service.name` | `checkout` | 10741616911208802865 |
| `resource` | `k8s.pod.name` | `checkout-7f9c` | 10741616911208802865 |

The pod sends many log records of two kinds: `GET /cart` and `POST /cart`, both with the status 200. They are two sets, with three rows each:

| `field_context` | `field_name` | `field_data_type` | `string_value` | `number_value` | `resource_hash` | `attrs_hash` |
|---|---|---|---|---|---|---|
| `attribute` | `http.method` | `string` | `GET` | 0 | 10741616911208802865 | 2561286809523540330 |
| `attribute` | `http.route` | `string` | `/cart` | 0 | 10741616911208802865 | 2561286809523540330 |
| `attribute` | `http.status` | `float64` | | 200 | 10741616911208802865 | 2561286809523540330 |
| `attribute` | `http.method` | `string` | `POST` | 0 | 10741616911208802865 | 8886857014765136525 |
| `attribute` | `http.route` | `string` | `/cart` | 0 | 10741616911208802865 | 8886857014765136525 |
| `attribute` | `http.status` | `float64` | | 200 | 10741616911208802865 | 8886857014765136525 |

A gauge `http.server.active_requests` of the resource `service.name = checkout`, with one series that has the label `http.method = GET`, gives these rows:

| `metric_name` | `field_context` | `field_name` | `string_value` | `attrs_hash` | `in_hash` |
|---|---|---|---|---|---|
| empty | `resource` | `service.name` | `checkout` | 0 | true |
| empty | `metric` | `__name__` | `http.server.active_requests` | 0 | false |
| `http.server.active_requests` | `resource` | `service.name` | `checkout` | 0 | false |
| `http.server.active_requests` | `attribute` | `http.method` | `GET` | the id of the series | true |

The first row is the row of the resource, with the signal `metrics`. The second says that the resource has the metric. The third says that the metric has the value `checkout` of `service.name`. The fourth is a row of the series.

## How to read keys?

The keys of logs:

| Field context | Keys | Data type |
|---|---|---|
| `resource` | Resource attributes | `string` |
| `scope` | `scope_name`, `scope_version`, scope attributes | `string` |
| `log` | `severity_text`, `event_name` | `string` |
| `log` | `severity_number` | `int64` |
| `attribute` | Attributes of the log record | `string`, `bool`, `float64` |
| `body` | Paths of a JSON body, when the JSON config is enabled | See below |

The keys of traces:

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

- **The data type is that of the stored column.** The logs and traces exporters store resource and scope attributes as strings, and an int attribute and a double attribute in one `Float64` column. A field with values of two types has two keys.
- **The list is a superset of the key tables of the exporters.** The logs exporter leaves out keys that look random (`keycheck.IsRandomKey`), and the traces exporter leaves out a span attribute that is NaN. Both are keys here.
- **A map or a slice attribute.** For logs it is one `string` key, because the logs exporter stores it as one JSON string. For traces the keys are the leaves, with a dotted name and the index for the items of a slice.
- **The paths of a JSON body** are the keys that the JSON writer puts in `signoz_metadata.field_keys`, with the same data types. An array has one key with the type of the array (`[]string`, `[]int64`, `[]float64`, `[]bool`, `[]json`, `[]dynamic`).
- **A key of a metric has the metric name.** The keys of a metric are its labels and the attributes of its resources. A label has the context `scope` or `attribute` and the data type `string`.

A key has one row for each day and each collector that wrote it, until a merge. So a read must group by the key columns, or use `FINAL`:

```sql
SELECT field_context, field_name, field_data_type
FROM signoz_metadata.distributed_field_keys_v2
WHERE signal = 'logs' AND source = ''
GROUP BY field_context, field_name, field_data_type
```

A read of a time range must compare the day of `last_seen`, and not `last_seen` itself. A key is written once per UTC day, so a key that is seen all day has the time of its one insert of the day, which can be before the start of the range:

```sql
SELECT field_context, field_name, field_data_type
FROM signoz_metadata.distributed_field_keys_v2
WHERE signal = 'logs' AND source = ''
  AND toDate(last_seen, 'UTC') >= toDate(toDateTime({start}, 'UTC'), 'UTC')
GROUP BY field_context, field_name, field_data_type
```

The keys of one metric:

```sql
SELECT field_context, field_name
FROM signoz_metadata.distributed_field_keys_v2
WHERE signal = 'metrics' AND source = '' AND metric_name = 'http.server.active_requests'
GROUP BY field_context, field_name
```

## How to read values?

There are four reads. The target field and each filter field have the context and the data type of their keys.

### The values of a field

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

- **`metric_name` is always empty for logs and traces.** The condition is required for metrics, and the reads keep one shape for all signals.
- **The start of the range is on the day of `last_seen`.** A resource or a set is written one time in a UTC day, with the time of its first push of the day.
- **The end of a range in the past is on `first_seen`**, as the `HAVING` above. A merge keeps one row for a value of a resource in a week, with its last time. With the end on `last_seen`, the read loses a value that is seen in the range and again later in the week. A read of a range that ends now has no `HAVING`.

### With a filter on a resource field

The filter gives the ids of the resources that match, and the read keeps the rows of the target field with those ids. The target can be a resource field or a record field.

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

All rows of a resource are on one shard, so the subquery runs on each shard alone.

### With a filter on a record field

The filter gives the sets that match. A set is of one resource, so the read compares both ids, as one hash of the two:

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

### With a filter on a resource field and on a record field

The condition of the resource is inside the subquery of the sets, and not beside it. A set of the subquery is then of a resource that matches, so the outer read needs no second condition:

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

### A filter and a range in the past

Such a read has the end of the range in the `WHERE` clause of the outer read and of each subquery, as `AND first_seen < toDateTime({end}, 'UTC')`. A minmax index on `first_seen` leaves out the parts and the granules with no row from before the end.

### Metrics

The four reads are the same for the labels of a metric, with the signal `metrics` and the `metric_name`. The values of a resource attribute have two more reads.

The values of a resource attribute for one metric:

```sql
SELECT string_value
FROM signoz_metadata.distributed_field_values_sets
WHERE signal = 'metrics' AND source = ''
  AND field_name = 'k8s.namespace.name' AND metric_name = 'http.server.active_requests'
  AND field_context = 'resource'
GROUP BY string_value
```

That read is complete only when the attribute has no row for the metric in `field_days_over_limit` on a day of the read. Look for the row from the day before the start of the range:

```sql
SELECT count() > 0
FROM signoz_metadata.distributed_field_days_over_limit
WHERE signal = 'metrics' AND source = ''
  AND field_name = 'k8s.namespace.name' AND metric_name = 'http.server.active_requests'
  AND field_context = 'resource' AND day >= '2026-11-24'
```

With such a row, go through the resources that have the metric:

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

A read with a filter on a resource must use the rows with no metric name. The rows with a metric name have the `resource_hash` of the first resource that had the value.

### Rules for each read of values

- **`GROUP BY` the value, and not `SELECT DISTINCT`.** A projection serves a read with no filter, and only with `GROUP BY` and the day of `last_seen`. For a read with a filter, a `SELECT DISTINCT` with a limit stops early in the rows of the target field only. The subquery of the filter has no early stop, and it is most of the read when the filter value has many rows.
- **A read with a limit has `ORDER BY` the value.** Without it, two calls can give different values.
- **`IN` with a subquery, and not a join.** A `SEMI LEFT JOIN` on `resource_hash` reads the same rows and can take less time. It reads the value column for each row of the field, where `IN` reads that column only for the rows that match, and it takes more memory.
- **No `DISTINCT` in a subquery of `IN`.** The server makes a set of the result of the subquery.
- **A subquery in its place, and not a `WITH` clause that the query names two times.** The server runs such a clause one time for each place.

## How to know that an answer is not complete?

| Sign | What it means |
| --- | --- |
| A key with no rows of values | The writer stored no value for the field. The causes are a value that is not a value to filter on (the list is in [README.md](README.md)), a field past the bound of counted fields, and the cases of "Details by signal". |
| A row of a record field, or of a label with a set, with `in_hash = false` | The field is over its limit of values. Its rows are a sample, and a read with a filter on it is not exact. |
| A row of a resource attribute with no metric name and `in_hash = false` | The attribute is over its limit of 100,000 values. Each value still has its row. The `resource_hash` of its resources is then not the hash that the logs and traces exporters store. |
| A row with `attrs_hash = 1` | The resource, or the metric of the resource, is past its limit of sets in the day. The row is of the resource, and not of one set. |
| A row of a resource attribute in `field_days_over_limit` with a metric name | The rows with the name of that metric do not have all values of the attribute for the day. Use the read through `__name__`. |

Three cases have `in_hash = false` and are not a sample:

- **A field of a span event** is never in a set. Its row has the `attrs_hash` of the span that had the value first.
- **A field of a body with more than 32 values in its set.** A read with a filter on such a body field gives the values of the first record that had the value, and not of each record that has it.
- **The rows of metrics with no set:** the row of `__name__`, a resource attribute with a metric name, and `quantile` of a `.quantile` series.

## Details by signal

- **The scope fields have the name and the version of the scope.** A read of traces gives them for `scope.name` and `scope.version`. A read of logs gives them for `scope_name` and `scope_version`, and also for `name`, `scope.name`, `version` and `scope.version`. A scope attribute with one of these names has its key and no value.
- **Logs: the arrays of a body.** Each element of an array that is not an object is a value of the key of the array. A path below an array of objects, such as `items[].sku`, has a value for each object of the array.
- **A name two times.** A resource that has a name two times has one row, of the last value. A record that has a name two times has a row for each of the two values.
- **Traces: the calculated fields.** A span has the key of a calculated field, such as `http_method`, only when it has a value for the field.
- **Metrics: a name has one value for a series.** An attribute of the resource takes the place of an attribute of the scope with its name, and that of the scope the place of one of the point, as in the labels that the metrics exporter stores. An attribute whose place is taken has no key and no value.
- **Metrics: `__name__`.** The row has the context `metric` and no key. An attribute with the name `__name__` has no key and no value. The table can also have rows of `__name__` with the context `resource`, from a writer of an earlier version. They are kept for 30 days, and a read of a range that has them must take both contexts.
- **Metrics: `quantile` of a `.quantile` series** has one row for a metric and a quantile, with no set and the `resource_hash` of the first resource that had the quantile. A read with a filter on `quantile` must not use that `resource_hash`.
- **Metrics: `le` of a `.bucket` series** has no key and no value. On a gauge, a sum, and the `.count`, `.sum`, `.min` and `.max` series of a histogram, `le` and `quantile` are labels as any other.
- **Metrics: a series with no labels** has no set. Its metric has the row of `__name__` and the rows of the resource attributes only.
- **Metrics: a point that the metrics exporter does not store has no rows:** a point with a value, a sum, a minimum, a maximum or a quantile that is not a number, and an exponential histogram that is not delta. The writer has the rows of each delta exponential histogram, also when the setting `enable_exp_hist` of the metrics exporter is off.

## Known gaps

- **Data that arrives late has the time of its insert**, and not the timestamps of its records. A value that is new in such data is not in a read of a range that ends before the insert.
- **A range in the past can give a value that is not in it.** With the end on `first_seen`, a value that was seen before and after the range in the same week, and not in it, is in the result.
- **Two attributes that are both out of the id of a resource** are related only through the other attributes.
- **Two sets with one hash.** The read with `cityHash64(resource_hash, attrs_hash)` would give the values of a set that does not match. 64 bits make that improbable.
- **Past the bound of the ids of metrics, no row says that values are missing.** A series that is new has no label values, and a resource that is new for a metric has no row of `__name__`, until the next UTC day. The sign is on the collector: see "How to size the sets of ids?" in [README.md](README.md).
- **The first minutes of a day** can have the values of a resource attribute of a metric and not yet its row in `field_days_over_limit`.
