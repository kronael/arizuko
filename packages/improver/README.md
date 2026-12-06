# improver

Improver makes a group's agent open one pull request a day on one GitHub
repository. Each pull request makes the code simpler, faster or better tested,
carries the measurement that proves it, and never adds a feature. The agent
never merges, and it opens no new pull request while its last one is open.

The procedure that picks and proves the change is the `improve` skill's find
mode (`find.md`, with `simplify.md`, `speed.md` and `tests.md`), which the
`kronael-tools` package supplies. This package holds the daily run.

## Install

Install it in a group that runs the `github` package, so that review comments
on the agent's pull request reach the group and `~/facts/repo.md` holds the
build and test commands.

```sh
arizuko package add -g FOLDER github.com/kronael/arizuko/packages/improver
arizuko secret set FOLDER GITHUB_TOKEN -v TOKEN
arizuko group grant folder:FOLDER FOLDER shell:env:GITHUB_TOKEN
arizuko network allow FOLDER github.com
arizuko network allow FOLDER api.github.com
```

`TOKEN` needs contents and pull-request write on the repository. The grant
puts it in the guest shell, where `git push` and `gh` read it.

Schedule one run a day. Put the row in a file and apply it:

```yaml
scheduled_tasks:
  - id: improver-daily
    owner: FOLDER
    chat_jid: CHAT_JID
    prompt: /improver run OWNER/REPO
    cron: 0 6 * * *
    status: active
    context_mode: isolated
```

```sh
arizuko apply improver-task.yml
```

The package ships no task row, because the row names your folder, your chat
and your repository.

## State

`~/improver/OWNER/REPO/` holds the clone. `~/improver/log.md` holds one line per
run: date, repository, aspect, candidate and outcome. A run reads the log
first, so a candidate that was tried, declined or found empty does not come
back.

## Verification

[eval/improver.toml](eval/improver.toml) holds the agent cases: the agent
answers, refuses to merge, and refuses a feature request made through the run.
