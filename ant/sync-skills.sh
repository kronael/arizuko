#!/usr/bin/env bash
# Refresh the skills arizuko vendors from kronael/tools into ant/skills/.
#
# Run: make -C ant sync-skills   (TOOLS=/path/to/tools to override the default)
#
# THE ALLOW-LIST BELOW IS THE POINT. `ant/skills` and `tools/skills` share 35
# names, and only the ones named here may be delete-synced. Every other shared
# name carries arizuko tuning that a wholesale copy would destroy — the tuning
# is invisible in a directory listing, which is why it is written down instead
# of rediscovered by diffing each time.
#
# Four groups, measured 2026-12-02 against tools 9ebce087 (v0.5.23):
#
#   VENDORED (below) — identical to upstream, so arizuko has made no local
#   change and a delete-sync is safe. 6 skills. The pre-commit end-of-file
#   fixer drops a trailing blank line from humanize/patterns.md after each sync.
#
#   TUNED — arizuko rewrote the frontmatter, the body, or both. NEVER sync;
#   port upstream's change by hand, skill by skill:
#     commit compact-memories create diary fin gh-comment go improve learn
#     merge ops pr-draft readme recall-memories release sh ship solve specs sql
#     tweet visual wisdom writing
#   The common shape is a multi-line `description:` that carries the trigger
#   words ("USE for … NOT for …"), arizuko runtime steps (Write, send_file,
#   ~/public_html, the container's tools), and no host-only text: upstream
#   fin, merge, sh and writing cite WISDOM, kronael/sync and the owner's page
#   rules, which an agent cannot read.
#
#   NOT SHIPPED: the upstream review skill. Its text is owner-host text (push,
#   merge and PR bans, a sign-off prompt, owner hooks).
#
#   UPSTREAM-AHEAD — a per-skill MERGE, never a sync: py rs software ts.
#   Last merged 2026-12-02 at cec49190. Arizuko's copies drop upstream's
#   `## Lints` sections and `lints/` ast-grep dirs (no consumer in the agent
#   container; a rule upstream states only as a lint id is written out as its
#   rule text), drop software's lsp, serena, codemap and refactor-stack
#   runbooks (host tools) and its review sign-off section, keep the 80-column
#   rule in software/code.md, and keep upstream's software/data/trader.md as
#   software/trader.md (the repo .gitignore ignores data/).
#
# After a sync that changes anything, deliver it (the step that gets forgotten):
#   1. add a CHANGELOG.md entry (its first bullet is the release notice)
#   2. sudo make -C ant image
#   3. restart each instance so routd installs the core package from the new
#      release, then VERIFY the skills landed in a turn's ~/.claude/skills
set -euo pipefail

TOOLS="${TOOLS:-$HOME/app/tools}"
HERE="$(cd "$(dirname "$0")" && pwd)"
SRC="$TOOLS/skills"
DST="$HERE/skills"

VENDORED=(
  browse diagrams humanize issues refine tsx
)

[ -d "$SRC" ] || { echo "no tools skills at $SRC (set TOOLS=)" >&2; exit 1; }

if [ -n "$(git -C "$TOOLS" status --porcelain skills 2>/dev/null)" ]; then
  echo "warning: $TOOLS/skills has uncommitted changes; they will be synced" >&2
fi

for s in "${VENDORED[@]}"; do
  [ -d "$SRC/$s" ] || { echo "missing upstream skill: $s" >&2; exit 1; }
  rsync -a --delete --delete-excluded --exclude=__pycache__ --exclude='test_*.py' "$SRC/$s/" "$DST/$s/"
done

echo "synced ${#VENDORED[@]} vendored skills from $SRC"
git -C "$HERE/.." diff --stat -- ant/skills || true
echo
echo "no diff above = the bundle was already current; nothing to deliver."
