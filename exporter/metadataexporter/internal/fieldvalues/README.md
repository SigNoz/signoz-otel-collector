# Field keys and field values

A user who writes a filter needs the list of fields, and the values of a field. The tables of logs, traces and metrics are too large to scan for that. This package is the part of the metadata exporter that writes the fields and their values to three small tables of `signoz_metadata`.

This document explains how the writer works and how to run it. How to read the tables is in [READER.md](READER.md).

Terms used below:

- **Field key**: the field context, the name and the data type of a field that a user can filter or group by.
- **Resource**: one set of resource attributes, such as one pod. Its id is the `resource_hash`.
- **Set**: the fields of one record with their values, apart from its resource. Its id is the `attrs_hash`. For metrics, a set is the labels of one series of one metric: the attributes of its scope and of its data point. The attributes of the resource are not in it.
- **In the hash**: a field whose value is a part of the id of its resource or of its set.
- **Sample**: the limited rows of a record field or of a label that is over its limit.

## How does it work?

There are five parts:

1. **The tables** - what the writer stores.
2. **The ids of the day** - why a record that repeats costs no insert.
3. **The inserts** - what waits for ClickHouse and what does not.
4. **The limits** - what happens to a field with too many values.
5. **The fields over their limit** - how the collectors share that result.

```
push of logs, traces or metrics
  |
  | -- keys (kept in memory; a loop inserts them every 15 seconds)     -> field_keys_v2
  | -- resource_hash and attrs_hash of each record
  | -- set of the ids of the day (a known id has no insert)
  v
what is new in the day
  |
  | -- counts of new values (a field over its limit leaves the hash)
  | -- one async insert, and the push waits for it                     -> field_values_sets
  v
loop of 5 minutes
  |
  | -- inserts the fields that passed their limit on this collector    -> field_days_over_limit
  | -- reads the fields that passed their limit on any collector
```

### The tables

| Table | A row is | Kept for |
| --- | --- | --- |
| `field_keys_v2` | A field key | 90 days after the last write |
| `field_values_sets` | A value of a field, with the id of its resource and of its set | 30 days after the last write |
| `field_days_over_limit` | A field and a UTC day on which a collector counted more values of the field than its limit | 30 days |

- **The key list of a signal must be complete.** A reader must be able to list every field that the stored data has. A key needs no value that can be stored: an attribute with an empty value, a long value or NaN has a key.
- **The values are best effort.** A field with too many values has a sample of them, and a row says so.
- **A failed insert of this package is not an error of the push.** The data of the signal is exported with or without the metadata.

### The ids of the day

A row for each field of each record would be as large as the data. So the writer gives an id to each thing that repeats, and writes it one time in a UTC day.

- **A key, a resource and a set are each written one time in a day.** A resource has one row for each of its attributes. A set has one row for each of its fields, with the `resource_hash` of the record.
- **A set of ids in memory says what has rows in the day.** A record of a known resource and a known set costs the hashes of its attributes and fields, and one lookup for each. Only a push with something new has an insert.
- **What sends in the last hour of a day is also written for the next day**, with 00:00 UTC of the next day as its time. Each has its own moment in that hour, so the collectors do not write all of them in the first push after 00:00.
- **The times of a row are the clock of the collector** at the push, and not the timestamps of the records. A record timestamp comes from the sender and can be wrong.
- **`resource_hash` is the hash in the resource fingerprint of the logs and traces exporters** (`fingerprint.FingerprintHash`). The rows of a resource here and in `logs_v2_resource` and `traces_v3_resource` have the same number, while no attribute of the resource is over its limit.
- **A value that is not a value to filter on has no row.** These are an empty string, a string of ASCII white space only, a string with a line break, a string of more than 256 bytes, NaN and the infinities, a map, a slice and bytes, the message of a body, and the key of an array of objects. The field keeps its key, and it is not a part of the set of its record.

### The inserts

- **Keys are not on the path of a push.** A push records its keys in memory. A loop inserts the keys that wait every 15 seconds, sooner when 65,536 keys wait, and once more when the collector stops, with 5 seconds for that last insert. After a failed insert, the keys wait for the next one.
- **Values are on the path of a push, and the push waits.** The collector keeps no values in memory between pushes. The insert is async and waits for the flush and for the distributed table, so the wait is about `async_insert_busy_timeout`. The push waits for the insert at most the `timeout` of the exporter, which is 5 seconds by default, and never more than 30 seconds. After that the insert is cancelled and counts as failed.
- **After a start of the collector, most pushes have an insert**, until the resources and the sets of the day are written.
- **After a failed insert, the writer skips the values for 15 seconds.** So a server that fails does not get an insert from each push, and a push does not wait for one. The pushes of that time record their keys only. A resource or a set counts as written only when the server has its rows, so one that keeps sending is written by its first push after the pause.

### The limits

Each value of a field in a set can make a new set, with a row for each field of the record. Each value of a resource attribute makes a new resource. So the writer counts the new values of each field in a UTC day, and a field with more values than its limit leaves the hash.

| Field | Limit of new values in a UTC day | Why |
| --- | --- | --- |
| A resource attribute | 100,000. `service.name` has no limit. | Most reads filter on `service.name`. |
| A number, in each field context | 64 | A number with many values is a measure, such as a duration or a size, and not a value that a user picks from a list. |
| Another field of a JSON body | 128 | A body has more fields than the attributes of a record, and fewer of them are fields that a user filters on. |
| Another field of the span or of the log itself, such as the name of a span | 4,096 | Most reads filter on these fields. |
| Another attribute of a record or of a scope | 1,024 | |
| A label of a metric, for one metric | 5,000 | |

For a field of logs or traces, the first line that fits gives the limit.

Rules that follow from this design:

- **A resource attribute over its limit leaves the id of the resource.** Each of its values is still one row, with `in_hash = false`. Each resource then gets a new id and is written one more time, and the id is not the hash that the logs and traces exporters store.
- **A record field over its limit leaves the hash of the sets.** The store then keeps a sample: the rows of its new values in a day on one collector, with `in_hash = false`. The sample is one more value than the limit, so that a reader can see that the values are not all.
- **A label over its limit leaves the hash too.** Its values are still written, up to 100,000 new pairs of a resource and a value in a day, which is the limit of a resource attribute. A label often names what a resource attribute names, such as the pod of a Prometheus exporter.
- **A body with more than 32 values in a set has no field in the set.** A body can have hundreds of fields, and a part of them in the set would depend on the order of the fields in the body. Each `field = value` of such a body is written one time in a day for its resource. The count is of the body fields that are still in the sets, so when enough fields of a large body pass their own limits, the other body fields are in the set from then.
- **A resource has a limit of 16,384 new sets in a UTC day**, and a metric of a resource has that limit of new series. The fields of a resource can have more combinations of values than a store can hold. Past the limit, each `field = value` is written one time for the resource, with the `attrs_hash` 1.
- **The counts are estimates.** The error is about 3% for a resource attribute, 6.5% for a record field and 13% for a label.

### The fields over their limit

A count is in the memory of one collector. `field_days_over_limit` shares the result between the collectors and keeps it over a restart.

Example. Three collectors A, B and C, and `user.id` with a limit of 1,024 values:

1. At 12:00 the count of A passes 1,024. A takes `user.id` out of its sets and inserts the row of the day.
2. B has counted 300 values. At its next read B finds the row and takes `user.id` out of its sets, with no count of its own.
3. C starts on the next day. It reads the rows before its first push, so its first set has no `user.id`.
4. On each later day on which a collector writes a full sample of `user.id`, that collector inserts the row of the day.

Rules that follow from this design:

- **Each collector reads the rows at its start and then every 5 minutes**, and inserts its own rows with each read and at its stop. The start waits at most 5 seconds for the read. After a failed read the collector has its own counts only, and after a failed insert the row waits for the next interval.
- **A row takes the field out for 7 days on a collector that starts.** A field such as a request id has a row for each day, so it is never counted from zero.
- **A running collector never brings a field back.** The ids that it wrote ahead for the next day have the field out. A field comes back when a collector starts and no row of the last 7 days has the field.
- **A field of logs or traces with a row of the day has no more sample that day.** Without this rule each collector, and each start of one, adds a sample of the field for the same day. A label of a metric keeps its sample.
- **A missing table does not stop the writer.** The read and the insert fail with a warning, and each collector counts alone.

### Metrics

Metrics use the same parts, with these differences:

- **The metric name is the name of the stored series.** The metrics exporter stores a histogram as the series `.count`, `.sum`, `.min`, `.max` and `.bucket`, an exponential histogram without `.bucket`, and a summary as `.count`, `.sum` and `.quantile`. Each of these names is a metric here, with its own keys, rows and counts.
- **A row of `__name__` says that a resource has a metric.** It has the field context `metric`, no metric name and no set, and it is written one time in a day for a metric and a resource.
- **The values of a resource attribute are also written with the name of each metric**, so that a read of the values for one metric needs no subquery. An attribute over its limit of 100,000 has no such rows. The collector then writes a row in `field_days_over_limit` for the attribute, for each metric and day.
- **An id with no room in the set of ids is left out.** A series comes again at each interval of its metric. If the set dropped its id, its rows would be written again at each push. So past four fifths of the room of a day, nothing that is new has rows until the next UTC day, but the resources and the keys. The writer logs a warning.

## How to enable it?

The writer is off by default, and runs only when the exporter itself is enabled. The migrations 1003 to 1007 of `signoz_metadata` in the schema migrator make the tables, their index and their codecs.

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
      # smallest is 33554432 (32 MiB).
      metrics_id_set_bytes: 268435456
      # That size for logs and for traces.
      logs_id_set_bytes: 33554432
      traces_id_set_bytes: 33554432
```

The section is named `field_values` because the same writer writes the keys and the values of the fields. The paths of a JSON body have keys and values only when the `json` setting of the exporter is enabled.

Do not enable the writer on data with a resource attribute that has a new value in each record, such as a request id. The limit takes such an attribute out of the id, but each of its values is still one row and one id.

## How to size the sets of ids?

An id takes about 50 bytes of memory for each day that the set holds, and the set holds two days. 12 of the bytes are in the room that the config sets. So 32 MiB holds 2.8 million ids of a day, and 256 MiB holds 22.3 million.

| Signal | When the set is full | Sign | Fix |
| --- | --- | --- | --- |
| Logs, traces | The set drops its oldest ids, and their rows are written again at the next push. | The metric `otelcol.timebucketedset.bucket.evictions`. | A larger `logs_id_set_bytes` or `traces_id_set_bytes`. |
| Metrics | Past four fifths of the room, which is 17.9 million ids with the default, nothing that is new has rows until the next UTC day, but the resources and the keys. | The warning of the collector, and `otelcol.timebucketedset.id.count` near that number. | A larger `metrics_id_set_bytes`. |

For metrics, an attribute with a value for each pod takes one id for each pod and metric, so a collector with many pods needs more than the default. A day at the bound of the default size is about 0.8 GiB of memory.

## Known gaps

- **Data that arrives late has the time of its insert.** A value that is new in such data is not in a read of a range that ends before the insert.
- **The limit is the count of one collector.** No read adds the values that two collectors have of one field. A restart loses the counts, and a collector that ends with no stop also loses the rows that it did not insert yet.
- **A signal counts a bounded number of fields:** 4,096 names of resource attributes, 16,384 record fields, 131,072 labels of metrics. A later resource attribute is not counted and stays in the id. A later record field or label has its key and no values.
- **A sample for each collector.** The collector with the full sample inserts the row of the day at its next interval, and each other collector reads it at its own next interval. So a field that fills its sample in less than two intervals still has a sample from each collector that runs.
- **Two ids for one set after a field comes back.** Until all collectors have started again, some have the field in their sets and some do not.
- **Past the bound of the ids of metrics, no row says that values are missing.** The signs are the warning and the metric above.
- **The memory of the keys is bounded.** The writer remembers about one million written keys; past that, a key is written again in each insert in which it is seen. About four million keys can wait for an insert; past that, a key waits for its next record, and the writer logs a warning.
