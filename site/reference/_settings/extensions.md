| `extensions` | object | `{}` | Which installed extensions are on, whether their agent tools are offered, the extension index to use, extra sources, whether only sandboxed ones run, and each extension's own settings. See [extensions](#extensions). |

### extensions

Used by [extensions](../guides/extensions.md). Settings ▸ Extensions and each extension's own Settings page write it.

```json
"extensions": {
  "enabled": { "acme.jira": false },
  "agentTools": { "acme.jira": false },
  "decorations": { "acme.jira.refs": false },
  "indexUrl": "https://extensions.example.com/index.json",
  "indexPublicKey": "3q2+7w…=",
  "requireSandbox": true,
  "sources": [{ "repo": "acme/flint-extensions", "name": "Acme" }],
  "acme.jira": { "site": "acme.atlassian.net", "pollMinutes": 10 }
}
```

| Key | Type | Default | Meaning |
|---|---|---|---|
| `enabled` | object of booleans | `{}` | `false` turns an installed extension off: its process stops and its commands, panels and status items disappear. Missing means on. |
| `agentTools` | object of booleans | `{}` | `false` keeps an extension's tools away from agents on Flint's MCP server. Missing means offered. |
| `decorations` | object of booleans | `{}` | Turns an extension's [marks in the editor](../guides/extensions.md#marks-in-the-editor) on or off, by decoration set id. Missing means the default the extension declares (on, unless it says otherwise). |
| `indexUrl` | string | `""` | Address of the signed [extension index](../extensions/index-format.md) Flint downloads when you click **Browse Extensions** or **Check for Updates**. Must be `https` (`http` only for `localhost`). Empty: `https://github.com/flint-ide/extensions/releases/latest/download/index.json`. |
| `indexPublicKey` | string | `""` | The Ed25519 public key (base64, 44 characters) the index must be signed with. Empty: the key built into Flint. Set it together with `indexUrl` to use an index of your own. |
| `sources` | list of objects | `[]` | Extra extension catalogs next to Flint's own, at most 20. Each is `{ "repo": "owner/repo" }` (a GitHub repository laid out like flint-ide/extensions) or `{ "index": "https://…/index.json", "publicKey": "<base64>" }` (a signed index; the key is required), with an optional `name` (at most 60 characters). The address must be `https` with no user name, password, query string or fragment. An invalid, duplicate or default entry is dropped. A source is listed in Settings ▸ Extensions ▸ Sources; installing from it asks once whether to trust it. See [From another source](../guides/extensions.md#from-another-source). |
| `requireSandbox` | boolean | `false` | `true` starts only extensions whose program runs in the [sandbox](../guides/extensions.md#the-sandbox). The others (no sandbox declared, declared off, or none available on this system) stay installed and are not started. Settings ▸ Extensions ▸ Only run sandboxed extensions. |
| `<extension id>` | object | `{}` | The extension's settings, described by its manifest. Values that don't fit the manifest are replaced with the manifest's defaults before the extension sees them. |

`indexUrl`, `indexPublicKey` and `sources` decide what Flint is willing to download and install from, so they are read from your own `settings.json` only; nothing in a workspace folder can set them. Flint never downloads the index on its own.

The objects of extensions that are not installed are kept, so uninstalling and installing again restores their settings. Secrets never go here: extensions keep them in the system keychain.
