| `agentBlame` | object | `{"enabled": true}` | Whether Flint remembers [which agent made a commit](../guides/git-and-github.md#which-agent-made-a-commit). See [agentBlame](#agentblame). |

### agentBlame

```json
{
  "agentBlame": { "enabled": true }
}
```

| Key | Type | Default | Meaning |
| --- | --- | --- | --- |
| `enabled` | boolean | `true` | Off, no new commit is remembered; what was recorded is still shown until you choose **Forget all…** in **Settings ▸ Agents**. |
