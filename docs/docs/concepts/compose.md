---
title: Docker Compose
---

# Docker Compose

Type `:compose` (or `:compose projects`) to see project names, status, container counts,
and Compose file paths on the connected Docker engine. Use the arrow keys to select
a project and Enter to open its services and containers. F5 reloads the table.
Backspace returns from services to projects and Esc closes the workflow.

![Compose projects with a running project and two containers](/img/compose-projects.png)

| From | Key | Action |
|---|---|---|
| Projects | `u`, `d`, `b` | Bring the selected project up, take it down, or rebuild it |
| Projects or services | `s` | Edit a scale command |
| Projects or services | `l` | Follow project logs |
| Services | Enter | Follow logs for the selected service |
| Services | `L` | Follow logs for the selected container |
| Services | `S`, `X`, `R`, `D` | Start, stop, restart, or remove the selected container |

Press Esc to stop following log output. F2 opens a list of workflows with commands
you can edit before running.

![Compose services showing running, stopped, and uncreated containers](/img/compose-services.png)

## Try it with a local project

Save this as `compose.yaml` in an empty directory.

```yaml
services:
  web:
    image: nginx:alpine
```

In the terminal, run `docker compose -p whaletui-demo up -d` and start WhaleTUI in
that directory. Open `:compose`, select `whaletui-demo`, and press Enter. To view
the same service directly, use `:compose -p whaletui-demo -f compose.yaml services`.
When finished, run `docker compose -p whaletui-demo down` from the directory
containing the file.

## Troubleshooting

- **Compose command unavailable.** Check that `docker compose version` works from the
  terminal that launches WhaleTUI.
- **Project missing.** Use `:context` to check the selected engine. Run
  `docker compose ls --all` against the same target to see the projects Docker reports.
- **Compose file unavailable.** File paths are resolved on the machine running WhaleTUI.
  Supply a local file with `-f` before the action when working with a remote engine.
- **SSH connection rejected by the workflow.** Use a Docker CLI context that points to
  the same engine, then select that context in WhaleTUI.
