# Logs pattern state extension

Keeps `signozlogspatternprocessor`'s pattern tree in ClickHouse (`distributed_log_pattern_snapshots`). The processor names it in its `state` setting, saves its tree through it every `snapshot_interval` and at shutdown, and at start loads the newest snapshot any collector saved within `lookback`. Status: development.

| Setting | Default | Meaning |
|---|---|---|
| `dsn` | `tcp://localhost:9000` | ClickHouse to read from. |
| `database` | `signoz_logs` | Database of the snapshots table. |
| `lookback` | `1h` | Older snapshots are ignored. |
| `timeout` | `30s` | Limit on each save and on the read at start. |

No snapshot in the lookback returns no state, and the processor starts empty.

```yaml
extensions:
  signozlogspatternstate:
    dsn: tcp://localhost:9000
processors:
  signozlogspatternprocessor:
    state: signozlogspatternstate
service:
  extensions: [signozlogspatternstate]
```
