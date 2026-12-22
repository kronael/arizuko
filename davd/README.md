# davd

davd serves group workspaces through WebDAV and a browser file UI. The image wraps the upstream `dufs` binary in Alpine.
It owns no store entities, identities, sessions, or application configuration.

[proxyd](../proxyd/README.md) enforces authentication, group scope, and write permissions before requests reach davd.

```text
browser or WebDAV client ──► proxyd /dav/ ──► davd:8080 /data
                                               │
                                               ▼
                                      DATA_DIR/groups on disk
```

## Interfaces and trust

| Interface                                             | Behavior                                                                  |
| ----------------------------------------------------- | ------------------------------------------------------------------------- |
| `/` and workspace paths                               | dufs directory UI and WebDAV methods on `/data`.                          |
| `/dav/` on proxyd                                     | User-authenticated entry; proxyd strips the prefix and confines the path. |
| `/health`, `/openapi.json`, `/metrics`, `/dash/davd/` | Not mounted by arizuko. The healthcheck is a TCP connect to `:8080`.       |

The image holds `dufs` and CA certificates on alpine, so no arizuko code runs in it to serve a page. The dashd hub tile probes `GET /`.

There are no resreg resources, MCP tools, IPC sockets, or calls to routd or authd.
Compose declares `depends_on: [routd]`; davd does not call routd.
The backend has no arizuko identity checks. Keep access behind proxyd.
`--allow-all` permits writes at the dufs layer; proxyd's `davAllow` guard decides which client writes may pass.

## State and configuration

Compose mounts the instance's `groups` directory read/write at `/data`.
Workspace files are davd's only persistent state. `schema.StoreReach` has no davd entry because davd never opens a store.

| Setting          | Default                         | Meaning                                                                   |
| ---------------- | ------------------------------- | ------------------------------------------------------------------------- |
| dufs command     | `--port 8080 --allow-all /data` | Generated command; davd reads no arizuko environment variables.           |
| `WEBDAV_ENABLED` | unset                           | Compose input that enables the profile and `/dav/` route.                 |
| `DAV_PORT`       | unset                           | Compose input for an optional `127.0.0.1:<DAV_PORT>:8080` mapping.        |
| `DATA_DIR`       | instance configuration          | Compose input selecting the host `groups` mount; not a davd process read. |

Edit instance configuration and regenerate compose through the CLI. See [installation](../INSTALL.md).
The Dockerfile uses `sigoden/dufs:latest` and `alpine:3.20`; the repository does not pin the dufs binary digest.

## Health and failure diagnosis

Docker connects to `127.0.0.1:8080` with busybox `nc -z` every 30 s, with a 5 s timeout and a 10 s start period. A TCP connect leaves no dufs access line.
Three failed probes mark the container unhealthy. The generated restart policy is `on-failure`.
An unhealthy status alone does not restart a running container.

A store or router outage does not stop an established dufs server from serving files.
A missing, unreadable, full, or read-only mount causes file operations to fail at the backend.
There is no arizuko retry queue or scheduler in this image.
Inspect container health, dufs stderr, and the proxyd request log when `/dav/` fails.
There is no `obs.Setup`, OTLP export, or Prometheus instrumentation in the wrapper.

## Limits and source evidence

The repository contains a Dockerfile and compose invocation, not dufs source or WebDAV integration tests.
The health probe establishes that dufs listens; it does not test authenticated writes, group confinement, or disk capacity.
Live upstream WebDAV behavior is not verified by local documentation checks.

Sources: [image](Dockerfile), [compose command](../compose/compose.go 'davdService'),
[proxy enforcement](../proxyd/main.go 'davAllow').
