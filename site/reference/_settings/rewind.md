| `rewind` | object | see below | What Flint keeps to [go back in a chat](../guides/ai-agents.md#go-back-to-an-earlier-message). See [rewind](#rewind). |

### rewind

```json
{
  "rewind": {
    "enabled": true,
    "days": 14,
    "maxTotalMB": 500,
    "maxFileKB": 5120
  }
}
```

| Key | Type | Default | Allowed |
| --- | --- | --- | --- |
| `enabled` | boolean | `true` | Off, nothing new is noted; what was noted stays until it is too old or cleared. |
| `days` | number | `14` | 1–365 |
| `maxTotalMB` | number | `500` | 10–10240. Over it, the oldest messages' files are deleted first. |
| `maxFileKB` | number | `5120` | 1–10240. Larger files are not kept. |
