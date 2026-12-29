#!/usr/bin/env bash
# Refresh the skills arizuko vendors from kronael/tools into ant/skills/.
#
# Run: make -C ant sync-skills   (TOOLS=/path/to/tools to override the default)
#
# The allow-list is for exact upstream copies only. Keep sandbox adaptations
# out of it and compare them by file before porting an upstream change.
#
# Reference: kronael/tools df49eb53e4e624c9739eb83ae91983e0f118b620.
#
# VENDORED: none.
#
# TUNED against that reference (workflow, frontmatter or sandbox paths):
#   browse commit compact-memories create diagrams diary fin gh-comment go
#   humanize improve issues learn merge ops pr-draft py readme recall-memories
#   refine release rs sh ship software specs sql ts tsx tweet visual wisdom
#   writing
#   create's nested modes have their own source attribution.
#
# AHEAD: improve adds a draft handoff to the package caller; recall-memories
# covers group-local pi transcripts. Arizuko-only workflows have no upstream
# source and are outside this sync.
#
# solve is tuned separately. The engineering reference for its local review
# before this pass was cec49190. Upstream host lints, provider runbooks and
# transcript tooling require a separate sandbox-compatible port.
#
# The release image carries this bundle. Verify that selected skills are
# readable at $CLAUDE_CONFIG_DIR/skills/ in a deployed turn.
set -euo pipefail

TOOLS="${TOOLS:-$HOME/app/tools}"
HERE="$(cd "$(dirname "$0")" && pwd)"
SRC="$TOOLS/skills"
DST="$HERE/skills"

VENDORED=()

if [[ ${#VENDORED[@]} -eq 0 ]]; then
  echo "no vendored skills to sync"
  exit 0
fi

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
