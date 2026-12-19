# Logs pattern state extension

Gives `signozlogspatternprocessor` the tree to start from: the newest snapshot any collector wrote to `distributed_log_pattern_snapshots` within `lookback`. The processor names it in its `state` setting and loads it at start. Status: development.

| Setting | Default | Meaning |
|---|---|---|
| `dsn` | `tcp://localhost:9000` | ClickHouse to read from. |
| `database` | `signoz_logs` | Database of the snapshots table. |
| `lookback` | `1h` | Older snapshots are ignored. |
| `timeout` | `30s` | Limit on the read at start. |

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
