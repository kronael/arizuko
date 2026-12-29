---
name: eval
description: Operational health and post-deploy gates for a running arizuko instance — the 23 checks, the error census, and the live-agent `anteval --smoke` gate. NOT for code review (use /code-review), NOT for logging a bug you already found (use /issues).
when_to_use: /eval, eval krons, eval sloth, check the instance, is the fleet healthy, agent stuck, cursor stalled, circuit breaker open, container timed out, errored messages, no reply from the agent, after a deploy, after a restart, before a tag, post-deploy gates, anteval, anteval --smoke, agent capability eval, error census, skill seeding, dispatch discovery, solve wiring, store serves what the daemons declare
---

# Eval Skill — arizuko

Checks operational health of running arizuko instances.
Run after deploys, on suspicion of a stuck agent, or periodically.
The 23 checks live in `checks.md`; the five post-deploy gates — build, ship,
schema, census, `anteval --smoke` — live in `gates.md`.

## Method: causes, not symptoms

Eval hunts ALL errors and maps each to its CAUSE — not just pass/fail health.
For every ERROR/WARN across journald, the turn logs and `audit_log`:

> `docker logs` does not work on this host — `/etc/docker/daemon.json` sets
> `log-driver: none`, so it exits 1 and piping it to `grep -c` answers 0, which
> reads as a healthy daemon. Compose forwards every container's output to the
> unit, so one query covers the instance and each line names its container:
> `sudo journalctl -u arizuko_${INSTANCE} --since '-1 hour' --no-pager | grep -iE '"level":"(ERROR|WARN)"'`
>
> ALWAYS keep `-i`: whapd writes `"level":"error"`. The journal holds no agent
> stderr, so ALWAYS read the failed turns' logs too:
> `sudo find /srv/data/arizuko_${INSTANCE}/groups -path '*/logs/container-*.log' -mmin -60 -exec grep -l '^=== Stderr ===' {} +`

1. **Census** — collect every distinct error with count + first/last seen. A
   rare error still counts; a swallowed one (see check 16) counts double.
2. **Cause** — trace each to its root, not the symptom line: which boundary
   swallowed it, which precondition wasn't gated, which contract drifted.
3. **Redesign** — propose the change that makes the bad state impossible-by-
   construction (`~/.claude/CLAUDE.md` System-change discipline): fail loud to
   the user, retry only transient (remote/DB-busy) errors, amend the ORIGINAL
   mechanism — never a symptom patch, never a parallel path.
4. **Record + sign-off** — write each proposal to `BUGS.md` (`/issues` form);
   the user signs off BEFORE any ship. NEVER auto-fix or auto-commit.
5. **Track over time** — error counts ARE the metric. A good redesign drives a
   whole class to zero across successive evals; re-run to confirm it's gone.

## Usage

```
/eval [instance]           # e.g. /eval krons  or  /eval  (checks all)
/eval <instance> routing   # single criterion
```

## Instances

Discover all: `sudo ls /srv/data/ | grep arizuko_`.
Data dir: `/srv/data/arizuko_<instance>/`.
Groups: `sudo ls /srv/data/arizuko_<instance>/groups/`.

---

## Reaching the store

Every owner's tables live on an ExtendDB server over PostgreSQL, one per host
and outside every instance's compose project; each instance has its own account,
`arizuko_<instance>` (`specs/8/42`). There is no file to open, and the
`store/<owner>/` directories a pre-v0.68.0 instance left behind are FROZEN: a
query against one answers what was true before the flip, which reads like a
healthy instance that stopped working (BUGS `L284` is this class).

Source this once per session. `sq` takes an entity and SQL over the view `e`,
which is `(pk, sk_s, attrs)`. The catalog is `dynamo_catalog` and the data is
`dynamo` (`INSTALL.md`); `list-accounts` there prints the account id. The
catalog keys tables by account, so ALWAYS filter on it: the same entity name
exists once per instance. `psql` takes the password from `~/.pgpass`.

```bash
INSTANCE=krons
PG_HOST=<PostgreSQL host of the store server>
ACCOUNT=<account id of arizuko_${INSTANCE}>
PG=postgresql://dynamo@${PG_HOST}:5432
sq() {  # sq <owner.entity> <sql over e(pk, sk_s, attrs)>
  local ent="$1"; shift
  local id
  id=$(psql "$PG/dynamo_catalog" -At -c \
    "select table_id from tables where account_id='${ACCOUNT}' and table_name='${ent}';")
  [ -n "$id" ] || { echo "no such entity: ${ent}" >&2; return 1; }
  psql "$PG/dynamo" -At -F'|' -c \
    "with e as (select pk, sk_s, item_data as attrs from \"_ddb_${id}\") $*"
}
```

An attribute is a DynamoDB-typed value, so a string field reads
`attrs->'<name>'->>'S'`. `sk_s` is the sort key: for `messages` and `audit_log`
its first 30 bytes are the instant, so a time window is a string comparison.
A flag is `"1"` when set and ABSENT when not — `= '1'` is the test, and there is
no stored zero.

```bash
sq routd.groups   "select count(*) from e"
sq routd.chats    "select sk_s from e where attrs->'errored'->>'S' = '1'"
sq routd.audit_log "select attrs->'outcome'->>'S', count(*) from e
                    where sk_s > '2026-09-15' group by 1 order by 2 desc"
```

## Where the rest lives

ALWAYS read the file the task needs; NEVER work from this page alone.

| Task | Read |
|------|------|
| Health of a running instance — the 22 checks, the report table, the known failure modes | `checks.md` |
| After a deploy or a tag — the five gates, `anteval --smoke` | `gates.md` |

**Never**: auto-fix, auto-commit. Every proposed fix goes to `BUGS.md` per
**Method** step 4 and waits for the user.
