---
name: sh
description: >
  USE for Bash, shell scripts, .sh files, shellcheck, or a pipeline failure.
  NOT for Python utilities (use py).
when_to_use: editing .sh files or writing shell scripts
---

# Bash

Read `software/code.md`. Use `set -Eeuo pipefail`, quote argument
expansions, and use `"${VAR:?message}"` for required configuration.
Use `mktemp -d` and an EXIT trap for scratch space you own. Parameterize
any privilege requirement.

For arbitrary file names, use `find ... -print0` with
`while IFS= read -r -d '' path` or `mapfile -d ''`. Feed a stateful
loop with process substitution so assignments survive. Track and wait
for child jobs. Verify scripts with `bash -n` and `shellcheck`.
