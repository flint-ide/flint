| `projectIssues` | object | see below | Issues from GitHub in projects: whether **Report to Issue…** is offered, and how many issues **Import Issues…** shows. See [projectIssues](#projectissues). |

### projectIssues

| Key | Type | Range | Default | Meaning |
|---|---|---|---|---|
| `writeBack` | boolean | | `false` | Offers **Report to Issue…** on a done item linked to an issue whose work was merged or got a pull request: a comment on the issue with the pull requests, and optionally closing it. Flint shows the issue and the exact comment in its own dialog and asks every time; agents never report. Off: nothing is ever written to an issue. |
| `maxResults` | integer | 1–100 | `50` | The most issues one search of **Import Issues…** (and `flint project issues`) shows, and the most issues one import takes. |

A value out of range is replaced with its default.
