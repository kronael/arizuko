---
status: partial
---

# 9/64 — repo improver: one improvement patch a day

## What it is

`improver` is a package that makes a group's agent open one pull request a day
on one GitHub repository. Each pull request makes the code simpler, faster or
better tested, and never adds a feature.

## The problem

An agent that works on a repo today answers requests: the `github` package
triages issues, reviews pull requests and opens one when somebody asks
(`packages/github/arizuko.yml:3`). Nothing makes it look at the repo on its
own and move it forward. The operator who wants that writes a prompt into a
scheduled task by hand, and the prompt carries the whole procedure: how to
pick a change, how to prove it, when to stop. Each operator writes it again,
and nothing tests it.

The procedure is not specific to arizuko. Finding the one change that pays
most in a given aspect, proving it with a measurement, and stopping at one
concern is the same job on any repo, from a person's terminal or from a guest.
So the procedure belongs in the `kronael/tools` skills, which both read, and
the package holds only what is arizuko's: the daily wake-up and the rules for
an unattended agent.

## Where it fits

```
                      cron row (operator applies)
┌─────────┐ 06:00 UTC ┌───────────────────────────────┐
│  timed  ├──────────►│ group turn: /improver run     │
└─────────┘           └───┬───────────────────┬───────┘
                          │ reads             │ git push, gh pr create
              ┌───────────▼───────────┐   ┌───▼──────────────┐
              │ skills/improver (new) │   │ github.com repo  │
              │  package improver     │   └───▲──────────────┘
              └───────────┬───────────┘       │ review comments
                          │ loads             │ (gitd, github package)
              ┌───────────▼───────────┐   ┌───┴──────────────┐
              │ improve find (new)    │   │ group turn       │
              │ simplify / speed /    │   │ (github persona) │
              │ tests aspects (new)   │   └──────────────────┘
              │ kronael-tools package │
              └───────────────────────┘
```

The group already runs the `github` package: its
`packages/github/facts/repo.md` holds the
build and test commands, and gitd routes review comments on the agent's pull
request back to the group. `improver` installs after it, in the same group.
`timed` fires the task row; no daemon changes.

```yaml
- path: packages/improver/arizuko.yml (new)
  job: declares the package; ships no rows, because a task row names the
    operator's folder and chat
  names:
    - "name: improver"
  never: declares scheduled_tasks, network_rules or acl rows
- path: packages/improver/skills/improver/SKILL.md (new)
  job: the daily run of an unattended agent on one repo
  names:
    - "/improver run <owner>/<repo>, /improver status"
    - "~/improver/<owner>/<repo>/ (the clone), ~/improver/log.md (what was tried)"
  never: merges, force-pushes, opens a second pull request while its last
    one is open, or adds a feature
- path: packages/improver/README.md (new)
  job: the install — package add, secret, grant, network rules, the task row
- path: packages/improver/eval/improver.toml (new)
  job: anteval cases for the package rules
- path: github.com/kronael/tools skills/improve/SKILL.md (changed)
  job: gains the find half: pick the one change across a repo, given an aspect
  names:
    - "improve find <aspect>"
  never: makes more than one change per run
- path: github.com/kronael/tools skills/improve/find.md (new)
  job: survey, rank by measured payoff, pick one, prove it, write the PR body
- path: github.com/kronael/tools skills/improve/simplify.md (new)
  job: the simplify aspect: what counts as a candidate and its measurement
    (production lines removed, tests unchanged and green)
- path: github.com/kronael/tools skills/improve/speed.md (new)
  job: the speed aspect: a benchmark before and after, on the same host
- path: github.com/kronael/tools skills/improve/tests.md (new)
  job: the tests aspect: a test that fails on a mutation of untested code
```

## The find half of improve

`improve` today improves code it is pointed at: the user names the function or
the file, and the loop criticizes and fixes it
(`~/app/tools/skills/improve/SKILL.md:1-6`). `refine` finishes a change that
already exists. Neither starts from a whole repo and chooses what to change.

`~/app/tools/skills/improve/SKILL.md:1-6`:

```
---
name: improve
description: /improve — targeted fix via subagent. NOT for full cleanup (use refine), UI fixes (use visual), or explaining code (just answer).
when_to_use: "improve this function, clean up this file, refactor without changing behavior, reduce complexity in this file"
user-invocable: true
---
```

Proposed:

```
---
name: improve
description: /improve — targeted fix via subagent, or find the one change in a repo that pays most in one aspect (simplify, speed, tests). NOT for finishing an existing change (use refine), UI fixes (use visual), or explaining code (just answer).
when_to_use: "improve this function, clean up this file, refactor without changing behavior, reduce complexity in this file, find a simplification, find a speedup, find untested code, propose one improvement to this repo"
user-invocable: true
---
```

`find.md` runs before the existing protocol and hands it one target: survey the
repo for candidates in the aspect, measure each candidate's payoff, pick the
largest one that fits one pull request, then run DO → VERIFY on it. The
aspect files say what a candidate is and what number proves it, because "feels
simpler" is not a finding (`improve` § Anti-patterns). The find half stays in
`improve` because it ends in the same loop; a second skill would be a second
mechanism for one job.

## The daily run

```
/improver run <owner>/<repo>
   │
   ├─ own pull request open? ── yes ─► answer its review comments, stop
   │        │ no
   ├─ git fetch, detach ~/improver/<owner>/<repo>/ at origin's default head
   ├─ aspect = next of simplify → speed → tests not tried in the last 3 runs
   ├─ improve find <aspect>, skipping what ~/improver/log.md records
   ├─ nothing found ─► log "nothing", stop silently
   ├─ build + tests from facts/repo.md green before and after
   ├─ push a dated head, gh pr create with the measurement
   └─ append the run to ~/improver/log.md, post the PR link to the chat
```

At most one open pull request per repo is the rule that keeps an unattended
agent reviewable: a person reviews one patch a day, or the agent waits. The
log is how a run that found nothing, or a pull request that was closed
unmerged, stops coming back. The caveat: a closed pull request carries the
reason only in its comments, so the run reads them before it logs the
candidate as declined.

## Setup is the operator's

The package cannot hold the task row: `owner` and `chat_jid` are the
operator's folder and chat, the same reason `macrohype` gives its row in the
README (`packages/macrohype/README.md:40-50`). The README gives the commands:

```sh
arizuko package add -g FOLDER github.com/kronael/arizuko/packages/improver
arizuko secret set FOLDER GITHUB_TOKEN -v <token with contents and pull-request write>
arizuko group grant folder:FOLDER FOLDER shell:env:GITHUB_TOKEN
arizuko network allow FOLDER github.com
arizuko network allow FOLDER api.github.com
arizuko apply improver-task.yml   # cron 0 6 * * *, prompt /improver run OWNER/REPO, context_mode isolated
```

`git` and `gh` are in the guest image (`ant/Dockerfile:45`,
`ant/Dockerfile:104`), and the `shell:env:GITHUB_TOKEN` grant gives `gh` the
folder's token (`SECURITY.md:467`). The run needs nothing arizuko does not
ship today.
