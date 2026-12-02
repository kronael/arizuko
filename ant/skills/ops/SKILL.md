---
name: ops
description: >
  DevOps and deployment — Dockerfile, systemd, GitHub Actions CI,
  monitoring, logging. USE for "write a Dockerfile", "add CI", "set
  up systemd", docker-compose, Ansible playbooks, PID files, deploy
  config, monitoring setup. NOT for app code (use the language skill).
user-invocable: true
---

# Ops

## Docker

- ALWAYS pin image versions (NEVER `:latest`)
- Multi-stage if intermediate layers >100MB
- Layer order: base + system deps → lang deps → fetch → copy source → build
- NEVER copy source into the base layer — it breaks the cache on every change
- Memory limit (2GB typical), build timeout (30m)

## Logging

- Format: `Mon DD HH:MM:SS.fff [LEVEL] message key=value`
- Log rotation via logrotate (not in app)

## Monitoring

- `/.well-known/live` for liveness, `/metrics` for Prometheus
- Prometheus labels: bounded enums only, NEVER unbounded values

## Error handling

- Exponential backoff (100ms…1600ms), only retry transient errors
- Alert after >10 persistent failures

## Configuration

- Precedence: flags > env vars > config file > defaults; fail fast on an
  invalid value at load.
- ALWAYS keep a secret in the server's environment or an uncommitted env
  file (mode 600) — NEVER in the repo, a log or a client bundle.

## Deploy

- ALWAYS follow the project's deployment instructions; if none exist, ask
  the user.
- Ansible: ALWAYS write a service's config before the task that first starts
  it, and restart it through `notify`. NEVER `meta: flush_handlers` unless a
  later task needs the restarted service.

## CI/CD

- Explicit make targets: `make build`, `make image`, `make test`
- ALWAYS debug builds locally; NEVER mix debug/release artifacts locally
