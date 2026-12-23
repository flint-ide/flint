| `devContainers` | object | see below | The programs [dev containers](../guides/dev-containers.md) are started with. See [devContainers](#devcontainers). |

### devContainers

| Key | Type | Default | Meaning |
|---|---|---|---|
| `cli` | string | `""` | The official Dev Container CLI: a name on your `PATH` or an absolute path. Empty: `devcontainer`. |
| `docker` | string | `""` | The Docker program, for example `podman`: a name on your `PATH` or an absolute path. Empty: `docker`. |

A relative path or a value that starts with `-` is refused.
