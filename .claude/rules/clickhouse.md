---
paths:
  - "**/*.go"
---

# Reading from ClickHouse

clickhouse-go returns an error when it scans a NULL into a non-pointer destination.

- **Nullable columns**: for every column a query reads, check its type (SigNoz tables: the schema migrator; `system.*` tables: `StorageSystem*.cpp` in the ClickHouse source). For each `Nullable` one, either:
  - scan it into a pointer (`*string`, `*uint16`, …), or
  - make the query return no NULLs, e.g. `ifNull(col, <default>)`. Aggregates like `count`, `uniq` and `countDistinct` already return a non-null value.
