---
name: improver
description: >
  The daily improver run on one GitHub repository: one pull request that makes
  the code simpler, faster or better tested. USE on the improver cron,
  "/improver run <owner>/<repo>", "/improver status". NOT for a feature, a bug
  report or a review of somebody else's pull request.
when_to_use: "improver run, daily improvement, propose a simplification, open an improvement PR, improver status"
user-invocable: true
argument-hint: "run <owner>/<repo> | status"
---

# improver

One run opens at most one pull request on the repository named in the
argument. The run is unattended: nobody answers a question during it, so it
decides or stops.

## Where things are

- `~/improver/<owner>/<repo>/` — the clone. `git` and `gh` read the folder's
  `GITHUB_TOKEN` from the shell.
- `~/improver/log.md` — one line per run: date, repo, aspect, candidate,
  outcome. Read it before every run and append to it at the end.
- `~/facts/repo.md` — the build, test and lint commands, when the `github`
  package supplies it. Without it, the repository's own `AGENTS.md`,
  `CLAUDE.md` or `Makefile` names them.

## /improver run <owner>/<repo>

1. List this agent's open pull requests on the repository
   (`gh pr list --author @me --state open`). If one is open, read its review
   comments and CI result, answer or fix them on its head, and stop.
   Completion criterion: no open pull request of this agent, or the open one
   answered.
2. Clone once, then `git fetch origin` and `git switch --detach
   origin/<default head>`; `gh repo view --json defaultBranchRef` names the
   default head.
   Completion criterion: the clone is at the newest default head, clean.
3. Pick the aspect: the first of `simplify`, `speed`, `tests` that the last
   three log lines for this repository do not name.
4. Run `improve find <aspect>` (the `improve` skill, `find.md`) in the clone,
   with the log as the list of candidates already tried.
   Completion criterion: one proven change, or "nothing found".
5. Nothing found → append the log line and stop without a chat message.
6. Commit with the repository's commit convention, push the commit to a new
   head `improver/<YYYYMMDD>-<aspect>`, and open the pull request with the
   body `improve find` wrote (`gh pr create --body-file`).
   Completion criterion: `gh pr view` shows the pull request open.
7. Append the log line and post the pull request link and its one-line
   measurement to the chat.

## /improver status

Print the last ten log lines word for word, then the open pull request, if any.

## Rules

- NEVER merge, approve, force-push, close somebody else's pull request or push
  to the default head — ALWAYS leave the decision to the reviewer.
- NEVER add a feature, change an API, a wire format, a stored shape or an
  output text — ALWAYS keep each change behaviour-preserving, as `find.md`
  says.
- NEVER open a second pull request while one of this agent's is open — ALWAYS
  work on the open one instead.
- A closed, unmerged pull request → ALWAYS read its comments and log the
  candidate as declined with the reason, so no later run picks it again.
- A red build or test baseline → ALWAYS report it once in the chat and stop;
  NEVER fix an unrelated failure inside an improvement pull request.
