---
name: ops
description: >
  USE for Dockerfile, Compose, systemd, GitHub Actions, Ansible, deployment
  or monitoring setup. NOT for application implementation (use software).
user-invocable: true
---

# Operations

Use the repository's deployment procedure. Read `software/code.md`
§ System changes and the applicable runbook:

| Work | Read |
| --- | --- |
| Images and containers | `software/docker.md` |
| Build and CI | `software/ci.md` |
| Ansible and deployment | `software/deploy.md` |
| Logs, metrics and alerts | `software/observe.md` |

For Ansible, write a service's config before starting it and restart
it through `notify`. Flush handlers early only if a later task needs
the restarted service. Make each run converge on the desired host state.
Keep one-time data cleanup out of the play. Check actual invocations and
inventories before removing an entry point or claiming a default is unused.
