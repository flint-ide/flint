| `localHistory` | object | see below | What [local file history](../guides/local-history.md) keeps. See [localHistory](#localhistory). |

### localHistory

```json
{
  "localHistory": {
    "enabled": true,
    "days": 14,
    "versionsPerFile": 100,
    "maxTotalMB": 500,
    "maxFileKB": 1024
  }
}
```

| Key | Type | Default | Allowed |
| --- | --- | --- | --- |
| `enabled` | boolean | `true` | Off, nothing new is recorded; what was recorded stays until it is too old or cleared. |
| `days` | number | `14` | 1–365. How long a version is kept after its text was replaced. |
| `versionsPerFile` | number | `100` | 2–1000 |
| `maxTotalMB` | number | `500` | 10–10240. Over it, the versions replaced longest ago are deleted first. |
| `maxFileKB` | number | `1024` | 1–10240. Larger files are left out. |
