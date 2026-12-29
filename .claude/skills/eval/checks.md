# Eval checks — arizuko

The twenty-one health checks, the report shape they fill, and the failure modes
production has already shown. `INSTANCE` and the `sq` helper come from
`SKILL.md` § "Reaching the store" — source it before the first query.

## Checks (run in order; each is independent)

### 1. Service health

```bash
INSTANCE=krons
sudo systemctl is-active arizuko_${INSTANCE}
# Split topology: containers are arizuko_<daemon>_<instance> (routd, runed, authd,
# onbod, proxyd, webd, dashd, davd, + adapters). Filter on the _<instance>
# suffix — "name=arizuko_${INSTANCE}" matches NOTHING (no bare arizuko_krons container).
sudo docker ps --filter "name=_${INSTANCE}" --format "{{.Names}} {{.Status}}"
```

**Pass**: systemd active + all containers Up, none `(unhealthy)`.
**Fail**: any container Exited, missing or `Up … (unhealthy)`: an unhealthy
container keeps `Up` and `RestartCount=0` while it does nothing.

---

### 2. Startup sequence (last 5 min)

```bash
sudo journalctl -u arizuko_${INSTANCE} --since "5 min ago" --no-pager | tail -30
```

**Pass**: see `"running"` (routd/runed) and `"channel registered"` (adapters) once
per restart.
**Fail**: no log activity at all for > 2 min (routd may be hung or polling stopped).

Red flags: `"error in message loop"`, `"circuit breaker open"`, `"failed to start MCP server"`.

---

### 3. Channel registration

```bash
sudo journalctl -u arizuko_${INSTANCE} --since "10 min ago" --no-pager \
  | grep -E "channel.registered|channel.connected|channel.disconnected"
```

**Pass**: each adapter (`telegram`, `discord`, etc.) shows `"channel registered"` after
each restart.
**Fail**: no `"channel registered"` after a stack restart → adapter lost connection.
Fix: `sudo docker restart arizuko_teled_${INSTANCE}` (or whichever adapter).

---

### 4. Message routing (cursor state)

```bash
# A chat's jid is its sort key; a message's position is its sort key, whose
# first 30 bytes are the instant. `sq` is in "Reaching the store" above.
sq routd.chats "select sk_s as jid, attrs->'agent_cursor'->>'S' as agent_cursor
                from e order by sk_s"

# Per chat: errored messages, and the newest message a PERSON sent.
sq routd.messages "select pk as jid,
    count(*) filter (where attrs->'errored'->>'S' = '1') as errored_msgs,
    max(substr(sk_s,1,30)) filter (where not attrs ? 'is_bot_message'
      and attrs->'sender'->>'S' not like 'arizuko%') as latest_user_msg
  from e group by pk order by pk"
```

**Pass**: `agent_cursor` is NULL or within a few minutes of `latest_user_msg`; `errored_msgs = 0`.
**Fail**: cursor many hours behind → message stuck; `errored_msgs > 0` → those turns erred and won't auto-recover until cleared.

If cursor is stalled, show the pending messages:
```bash
sq routd.messages "select substr(sk_s,1,30) as timestamp,
         attrs->'sender'->>'S' as sender,
         attrs->'is_bot_message'->>'S' as is_bot_message,
         substr(attrs->'content'->>'S',1,120) as content
  from e where pk = '<jid>' order by sk_s desc limit 10"
```

If `errored_msgs > 0` and routd is healthy, clear the errored messages to unblock recovery:
```bash
# The store is the daemons' own, so a delete here is a delete they see. Name the
# chat; never widen it.
sq routd.messages "delete from e where pk = '<jid>' and attrs->'errored'->>'S' = '1'"
sudo systemctl restart arizuko_${INSTANCE}
```

---

### 5. Container lifecycle (last hour)

```bash
sudo journalctl -u arizuko_${INSTANCE} --since "1 hour ago" --no-pager \
  | grep -E "spawning|exited|timeout|circuit.breaker|agent.error" | tail -30
```

**Pass**: containers spawn and exit cleanly (`"container exited"` with `"hadOutput":true`).
**Fail patterns**:
- `"container timed out with no output"` → agent hung (check agent logs below)
- `"container exited","code":1` → crash (check container log)
- `"circuit breaker open"` → 3+ consecutive failures; group stuck until new message

---

### 6. Container logs (per group, last run)

```bash
# Find groups with logs
ls /srv/data/arizuko_${INSTANCE}/groups/

# Check latest log for a group
FOLDER=main
ls -lt /srv/data/arizuko_${INSTANCE}/groups/${FOLDER}/logs/ | head -3
tail -30 /srv/data/arizuko_${INSTANCE}/groups/${FOLDER}/logs/$(ls -t /srv/data/arizuko_${INSTANCE}/groups/${FOLDER}/logs/ | head -1)
```

**Pass**: the header reads `Exit Code: 0` with nothing after it, and no
`(TIMEOUT)`.
**Fail**: another exit code, a reason in parentheses after it, or `(TIMEOUT)`.
Such a log carries `=== Stderr ===`; read it. A clean turn has that section only
under `LOG_LEVEL=debug`.

---

### 7. Task scheduler (routd)

```bash
# Tasks and their next run
sq routd.scheduled_tasks "select sk_s as id,
         attrs->'owner'->>'S' as owner,
         attrs->'cron'->>'S' as cron,
         attrs->'next_run'->>'S' as next_run,
         attrs->'status'->>'S' as status
  from e where attrs->'status'->>'S' = 'active' order by 4 limit 20"

# Recent task fires (last 24h)
# A run log's instant is the lead of its `sort`, so the window is a string
# comparison against the same fixed-width layout every stored instant carries.
sq routd.task_run_logs "select attrs->'task_id'->>'S' as task_id,
         substr(sk_s,1,30) as run_at,
         attrs->'status'->>'S' as status
  from e where substr(sk_s,1,19) > to_char(now() at time zone 'utc' - interval '24 hours',
                                           'YYYY-MM-DD\"T\"HH24:MI:SS')
  order by sk_s desc limit 20"
```

**Pass**: tasks with `next_run` values in the future; recent `task_run_logs` with
`status = 'success'`.
**Fail**: tasks with `next_run` in the past and no recent log → routd task ticker stalled.
Check: `sudo docker ps --filter name=arizuko_routd_${INSTANCE}`.

Also check routd logs:
```bash
sudo journalctl -u arizuko_${INSTANCE} --since "1 hour ago" --no-pager \
  | grep "routd" | grep -E "error|fired|scheduler" | tail -10
```

---

### 8. MCP sockets

```bash
# routd serves one socket per folder at ipc/<folder>/gated.sock. Nested folders
# nest the dir, so use find.
sudo find /srv/data/arizuko_${INSTANCE}/ipc -name 'gated.sock' 2>/dev/null || \
  echo "No MCP sockets found"
```

**Pass**: socket files present for each active group.
**Fail**: no sockets → IPC server not running; agents will fail on tool calls.
Note: sockets are created when a container starts, cleaned up after.
A missing socket during an active container run is an error.

---

### 9. Auth / proxyd health

```bash
# Proxyd's host port is assigned dynamically by compose — resolve it, don't hardcode.
PORT=$(sudo docker port arizuko_proxyd_${INSTANCE} 8080 2>/dev/null | head -1 | sed 's/.*://')
curl -sf http://localhost:${PORT}/health 2>/dev/null || \
  echo "proxyd not responding on ${PORT}"

# Check proxyd logs for errors
sudo journalctl -u arizuko_${INSTANCE} --since "1 hour ago" --no-pager \
  | grep "proxyd" | grep '"status":5' | tail -10
```

**Pass**: `/health` returns `{"ok":true}`; no 5xx in proxyd logs.
**Fail**: proxyd not responding → web UI down; 5xx → upstream error.

---

### 9a. Agent runtime authentication

```bash
# Check presence only; never print credential values.
sudo docker exec arizuko_runed_${INSTANCE} sh -c \
  'env | grep -qE "^(ANTHROPIC_API_KEY|CLAUDE_CODE_OAUTH_TOKEN|OPENAI_API_KEY|CODEX_API_KEY)="'

# Agent stderr reaches the turn logs, never the journal.
LOGIN_ERRORS=$(sudo find /srv/data/arizuko_${INSTANCE}/groups -path '*/logs/container-*.log' \
  -mmin -60 -exec grep -hF "Not logged in · Please run /login" {} + | wc -l)
echo "agent login errors: $LOGIN_ERRORS"
```

**Pass**: `runed` has at least one model credential and `LOGIN_ERRORS=0`.
**Fail**: no credential means generated `env/runed.env` dropped the operator
model credential; any login error means agent calls are failing before user
work begins. A spend-limit refusal shows in the same place: read the Stderr of
every failed turn log (check 16).

---

### 10. The store serves what the daemons declare

There is no migration chain and no version row: an entity is a table the owner
daemon asks for at boot, so the check is whether every declared entity is THERE.
A store that answers nothing looks healthy.

```bash
# Every table the server holds for this instance, by owner. `PG`, `ACCOUNT`:
# SKILL.md § "Reaching the store".
psql "$PG/dynamo_catalog" -At -c \
  "select split_part(table_name,'.',1) as owner, count(*) from tables
   where account_id='${ACCOUNT}' group by 1 order by 1;"
```

**Pass**: each owner a daemon runs for has at least its set, `audit_log` and
`resreg_scopes` included — routd 37, onbod 8, authd 8, runed 4 — and each
adapter that keeps tables has its own prefix. routd's and onbod's entities are
declared in `store/schema/entities.go` `EntitiesByOwner`.
**Fail**: a missing entity means that owner never booted against this endpoint;
its daemon answers `ResourceNotFoundException` on the first read that needs it.

---

### 11. Episodic memory (diary)

```bash
for g in $(sudo ls /srv/data/arizuko_${INSTANCE}/groups/); do
  d=$(sudo ls /srv/data/arizuko_${INSTANCE}/groups/$g/diary/ 2>/dev/null | wc -l)
  latest=$(sudo ls -t /srv/data/arizuko_${INSTANCE}/groups/$g/diary/ 2>/dev/null | head -1)
  entries=0
  if [ -n "$latest" ]; then
    entries=$(sudo grep -c "^## " /srv/data/arizuko_${INSTANCE}/groups/$g/diary/$latest 2>/dev/null)
  fi
  echo "$g: files=$d latest=$latest entries_in_latest=$entries"
done
```

Per group, check:
- **Has diary files** — active groups should have recent entries (within 7 days)
- **Summary maintained** — latest file has YAML `summary:` with current bullet points
- **Entry quality** — `## HH:MM` entries exist, concise, capture decisions not routine ops

```bash
# Read latest diary summary for a group
FOLDER=main
LATEST=$(sudo ls -t /srv/data/arizuko_${INSTANCE}/groups/${FOLDER}/diary/ 2>/dev/null | head -1)
sudo head -15 /srv/data/arizuko_${INSTANCE}/groups/${FOLDER}/diary/${LATEST}
```

**Pass**: active groups have diary entries from last 7 days with maintained summaries.
**Fail**: active group has no diary, or latest entry is weeks old, or summary is stale/missing.

---

### 12. Knowledge memory (facts)

```bash
CUTOFF=$(date -d "14 days ago" +%Y-%m-%dT%H:%M:%S)
for g in $(sudo ls /srv/data/arizuko_${INSTANCE}/groups/); do
  total=$(sudo ls /srv/data/arizuko_${INSTANCE}/groups/$g/facts/ 2>/dev/null | wc -l)
  stale=0; fresh=0
  for f in $(sudo ls /srv/data/arizuko_${INSTANCE}/groups/$g/facts/ 2>/dev/null); do
    va=$(sudo grep -m1 'verified_at:' /srv/data/arizuko_${INSTANCE}/groups/$g/facts/$f 2>/dev/null \
      | sed 's/.*verified_at:[[:space:]]*//' | tr -d '"')
    if [ -n "$va" ] && [[ "$va" < "$CUTOFF" ]]; then stale=$((stale+1)); else fresh=$((fresh+1)); fi
  done
  [ "$total" -gt 0 ] && echo "$g: total=$total fresh=$fresh stale=$stale"
done
```

Per fact file, check:
- **Has frontmatter** — `path`, `category`, `topic`, `verified_at`, `header`
- **Staleness** — `verified_at` older than 14 days = stale; should be refreshed via `/facts`
- **No hand-written facts** — facts must come from `/facts` skill (researched + verified)

```bash
# Sample a fact file
sudo head -20 /srv/data/arizuko_${INSTANCE}/groups/${FOLDER}/facts/$(sudo ls /srv/data/arizuko_${INSTANCE}/groups/${FOLDER}/facts/ 2>/dev/null | head -1)
```

**Pass**: facts have proper frontmatter, `verified_at` within 14 days, content is researched.
**Fail**: missing frontmatter, all stale, or hand-written content without verification.

---

### 13. User profiles

```bash
for g in $(sudo ls /srv/data/arizuko_${INSTANCE}/groups/); do
  u=$(sudo ls /srv/data/arizuko_${INSTANCE}/groups/$g/users/ 2>/dev/null | wc -l)
  [ "$u" -gt 0 ] && echo "$g: $u user profiles"
done
```

Per user file, check:
- **Has frontmatter** — `name`, `first_seen`, `summary`
- **Reflects real interactions** — `## Recent` section with dated entries
- **Not stale** — recent entries if user is still active

```bash
# Read a user profile
sudo cat /srv/data/arizuko_${INSTANCE}/groups/${FOLDER}/users/$(sudo ls /srv/data/arizuko_${INSTANCE}/groups/${FOLDER}/users/ 2>/dev/null | head -1)
```

**Pass**: active groups with multiple users have profile files; content matches interactions.
**Fail**: zero user profiles in a group with regular multi-user traffic.

---

### 14. Conversation archives

```bash
for g in $(sudo ls /srv/data/arizuko_${INSTANCE}/groups/); do
  c=$(sudo ls /srv/data/arizuko_${INSTANCE}/groups/$g/conversations/ 2>/dev/null | wc -l)
  [ "$c" -gt 0 ] && echo "$g: $c archived conversations"
done
```

Archives are written by the PreCompact hook when context window fills.
**Pass**: groups with long sessions have conversation archives.
**Fail**: active group with many sessions but zero archives → PreCompact hook may be broken.

---

### 15. Memory coverage (cross-group)

```bash
for g in $(sudo ls /srv/data/arizuko_${INSTANCE}/groups/); do
  d=$(sudo ls /srv/data/arizuko_${INSTANCE}/groups/$g/diary/ 2>/dev/null | wc -l)
  f=$(sudo ls /srv/data/arizuko_${INSTANCE}/groups/$g/facts/ 2>/dev/null | wc -l)
  u=$(sudo ls /srv/data/arizuko_${INSTANCE}/groups/$g/users/ 2>/dev/null | wc -l)
  c=$(sudo ls /srv/data/arizuko_${INSTANCE}/groups/$g/conversations/ 2>/dev/null | wc -l)
  echo "$g: diary=$d facts=$f users=$u convos=$c"
done
```

**Pass**: non-infrastructure groups (not `main`, `root`, `share`) have at least diary entries.
**Fail**: active group with zero memory stores → agent never invoked memory skills.

---

### 16. Errors summary (last hour)

```bash
# -i: whapd writes its level in lower case.
sudo journalctl -u arizuko_${INSTANCE} --since "1 hour ago" --no-pager \
  | grep -iE '"level":"ERROR"' | tail -20

# Failed turns: the agent's own errors are only here.
sudo find /srv/data/arizuko_${INSTANCE}/groups -path '*/logs/container-*.log' \
  -mmin -60 -exec grep -l '^=== Stderr ===' {} +
```

**Pass**: no ERROR lines and no failed turn, or only expected transient errors.
**Fail**: repeated same error → systematic issue needing investigation.

---

### 17. Skill mounts (per group, last turn)

Skills are not copied into a group: each turn mounts them from the selected
packages' `packages/<name>/skills/`, and
`groups/<g>/.claude/skills/<skill>/.disabled` leaves one out. The turn log lists
the mounts.

```bash
# The folder IS the sort key; a row's existence is the group being active.
last_log() {
  sudo find /srv/data/arizuko_${INSTANCE}/groups/$1/logs -maxdepth 1 -name 'container-*.log' \
    -printf '%T@ %p\n' 2>/dev/null | sort -rn | head -1 | cut -d' ' -f2-
}
for g in $(sq routd.groups "select sk_s from e"); do
  log=$(last_log $g)
  [ -n "$log" ] || continue
  echo "$g: $(sudo grep -c '/run/arizuko/.claude/skills/' "$log") skills mounted"
done
```

**Pass**: every group with a turn mounts skills.
**Fail**: 0 → the turn's package selection or the install is broken.

---

### 18. Dispatch discovery (skill descriptions)

```bash
# Every installed skill must produce a description
for d in $(sudo find /srv/data/arizuko_${INSTANCE}/packages -mindepth 3 -maxdepth 3 -path '*/skills/*'); do
  desc=$(sudo awk '/^description:/{f=1; sub(/^description:[[:space:]]*/,""); print; next} f && /^[^ ]/{exit} f{print}' "$d/SKILL.md" 2>/dev/null | tr '\n' ' ' | sed 's/^[>[:space:]]*//')
  if [ -z "$desc" ]; then
    echo "BROKEN $d — no parseable description"
  fi
done
echo "done"
```

**Pass**: no BROKEN lines — every skill produces a description for dispatch matching.
**Fail**: BROKEN skill → dispatch can't discover it → never matched → dead skill.
Fix: check the skill's SKILL.md frontmatter `description:` field.

---

### 19. Skill consistency (last turn vs core package)

```bash
# `last_log` is in check 17.
for g in $(sq routd.groups "select sk_s from e"); do
  log=$(last_log $g)
  [ -n "$log" ] || continue
  missing=""
  for s in $(sudo ls /srv/data/arizuko_${INSTANCE}/packages/core/skills); do
    sudo test -f /srv/data/arizuko_${INSTANCE}/groups/$g/.claude/skills/$s/.disabled && continue
    sudo grep -q "/run/arizuko/.claude/skills/$s (ro)" "$log" || missing="$missing $s"
  done
  [ -n "$missing" ] && echo "$g: MISSING$missing"
done
echo "done"
```

**Pass**: no MISSING lines — every core skill is mounted or disabled.
**Fail**: a skill is missing → the group's last turn predates the installed
package, or the install is incomplete.

---

### 20. Solve wiring

A turn reads the installed packages' manuals (rendered to
`ipc/<folder>/t-*/package-CLAUDE.md`, removed when the turn ends) and the hooks
that runed writes into the group's `.claude/settings.json`. The group's own
`.claude/CLAUDE.md` need not name solve.

```bash
core=/srv/data/arizuko_${INSTANCE}/packages/core
sudo grep -q "/solve" $core/CLAUDE.md || echo "core: manual does not name /solve"
sudo test -f $core/hooks/solve_nudge.py || echo "core: solve_nudge hook MISSING"

# A group with no turn yet has no settings.json.
for g in $(sq routd.groups "select sk_s from e"); do
  f=/srv/data/arizuko_${INSTANCE}/groups/$g/.claude/settings.json
  sudo test -f $f || continue
  sudo grep -q solve_nudge.py $f || echo "$g: solve_nudge hook not wired"
done
echo "done"
```

**Pass**: no line but `done`.
**Fail**: the manual or the hook is missing → no skill matching → agent runs blind.

---

### 21. Unanswered chats (humans outran the replies)

Check 4 asks whether the cursor MOVED. A chat can stay current and still answer
nothing: an `?observe` route advances the cursor without running a turn, so the
flag stays clear, the breaker stays closed and the census stays empty while a
tenant waits for days (BUGS `L320`, found on krons after three silent days).
This check asks about the OUTCOME instead — the newest human message against
the newest reply.

```bash
# A person waits: not a bot, not a synthetic sender, and not a message that was
# only observed — an observed MENTION still counts.
PERSON="not attrs ? 'is_bot_message'
  and attrs->'sender'->>'S' not like 'arizuko%'
  and attrs->'sender'->>'S' not like 'timed%'
  and attrs->'sender'->>'S' not in ('system', 'escalate', 'delegate')
  and (not attrs ? 'is_observed' or attrs->'verb'->>'S' = 'mention')"
sq routd.messages "select pk as chat,
    max(substr(sk_s,1,30)) filter (where $PERSON) as newest_human,
    max(substr(sk_s,1,30)) filter (where attrs->'is_bot_message'->>'S' = '1'
      and attrs->'verb'->>'S' is distinct from 'status') as newest_reply
  from e group by pk
  having max(substr(sk_s,1,30)) filter (where $PERSON)
    > '$(date -u -d '7 days ago' +%Y-%m-%d)'
  order by 2 desc"
```

**Pass**: every chat with a human message in the window has a `newest_reply`
later than its `newest_human`, or later by one round at most.
**Fail**: `newest_reply` is NULL or older than `newest_human` → that chat takes
messages and answers none.

Read the route before calling it a fault. A NULL reply is correct for a folder
nobody talks to, and for the `?observe` half of a route pair when the operator
meant plain messages to be observed. It is a fault when a person writes and
expects an answer:

```bash
# Which rule answers this chat, and which one only observes it.
sq routd.routes "select split_part(sk_s,chr(31),1)||' | '||split_part(sk_s,chr(31),2)
  ||' | '||split_part(sk_s,chr(31),3) from e where sk_s like '%<room-id>%' order by sk_s"
```

A `verb=mention` rule with an `?observe` twin one seq below means plain messages
are observed by design. Adding a `sender=` rule at the same seq answers one
person without opening the chat to everyone.

### 22. Inverted route pairs (an `?observe` twin that shadows its answer)

Check 21 tells you to read the route before calling a silent chat a fault. This
one asks whether the ROUTE is the fault.

`router.ResolveRoute` returns the FIRST match in `(seq, id)` order, and an
`?observe` route carries no verb — so it matches every message, **mentions
included**. An `?observe` row sitting at or above its answering twin therefore
shadows it completely, and the chat is deaf even to a direct mention. It reads
as configured-to-answer and answers nothing.

This names the pairs instead of asking you to spot them. It reads the sort key
as `<seq> <US> <target> <US> <match>`, and it covers the glob case, which is the
one a human eye misses:

```bash
sq routd.routes "
, p as (select sk_s,
         split_part(sk_s, chr(31), 1) as seq,
         split_part(sk_s, chr(31), 2) as target,
         split_part(sk_s, chr(31), 2) ~ '^[^?#]+[?]observe(#.*)?$' as observe,
         substring(split_part(sk_s, chr(31), 3) from 'room=([^ ]+)') as room
       from e)
select a.seq||' '||a.target as observes_first, a.room,
       b.seq||' '||b.target as answering_below, b.room
from p a join p b on a.sk_s < b.sk_s
where a.observe and not b.observe
  and a.room is not null and b.room is not null
  and (a.room = b.room
       or (b.room like '%/*' and a.room like rtrim(b.room,'*')||'%'))
  and not exists (select 1 from p c where c.sk_s < a.sk_s and not c.observe
    and c.room = a.room and c.sk_s not like '%sender=%')"
```

**Pass**: no rows. **Fail**: every row is a channel that reads as
configured-to-answer and answers nothing. A room whose own answering route sorts
before its observe row is not listed.

`router.Describe`'s own `shadowed_by` does NOT report this. It builds a
synthetic message for each route and tests it against the earlier ones, and a
glob predicate collapses to a filler token so the annotation never over-claims
— which means an earlier EXACT room intercepting a later glob is precisely its
blind spot. That is why the check lives here and not in the annotation.

For every target, the `verb=mention` row must sort BEFORE its `?observe` twin.
The shipped shape is the pair at adjacent seqs, answer first:

    seq 10  atlas/support          chat_jid=slack:… verb=mention
    seq 11  atlas/support?observe  chat_jid=slack:…

**An inverted pair:**

    seq 1  main?observe  platform=discord room=<guild>/<channel>
    seq 2  main/main     platform=discord room=<guild>/*  verb=mention

The observe row at seq 1 matches every message in that channel, so the
guild-wide mention route at seq 2 never runs.

**Two traps when reading this.** A room GLOB counts — `room=<guild>/*` at a
higher seq is still shadowed by a specific `room=<guild>/<channel>?observe`
below it. And a chat that DOES answer is not proof the routes are right:
engagement wakes an already-active thread whatever the table says, which is
exactly what hid this on the busier channel.

### 23. A container that never passes its healthcheck

A crash loop is loud: `RestartCount` climbs and `docker ps` says `Restarting`.
An adapter that never passes its healthcheck is **equally down and quieter** —
`RestartCount=0`, status `health: starting`, indefinitely. It reads as "still
coming up" for weeks.

Measured on marinade (BUGS `O2`): `emaid` sat at `health: starting` with
`RestartCount=0`, logging `[AUTHENTICATIONFAILED] Invalid credentials` every
~60s while routd deregistered the `email` channel every ~3 minutes. Nothing in
`docker ps` looked alarming.

```bash
sudo docker ps --format '{{.Names}}\t{{.Status}}' | grep -iE 'starting|unhealthy'
```

Any `unhealthy` row is a finding. A container that has been `starting` for more
than a few minutes is not starting — it is failing its healthcheck on a loop, and the
cause is usually a credential the platform rejects rather than a code fault.

Cross-check it against the channel registry: an adapter that keeps being
deregistered is the same fault seen from routd's side.

```bash
sq routd.audit_log "select attrs->'action'->>'S', count(*) from e
                    where sk_s > '<today>' and attrs->'action'->>'S' like 'channel.%'
                    group by 1"
```

A `channel.deregister` count that tracks `channel.register` is an adapter
flapping, not an adapter working. An adapter that works writes one
`channel.register` for each start: its three-minute heartbeat registers again
and writes no row unless the registration changed.


## Output pattern

After running checks, append findings to `.diary/YYYYMMDD.md`:

```markdown
## Eval — HH:MM UTC

Instance: <name>
Checked: <what was checked>

| Check | Result | Notes |
|-------|--------|-------|
| service health | pass/fail | ... |
| channel registration | pass/fail | ... |
| routing cursors | pass/fail | ... |
| container lifecycle | pass/fail | ... |
| task scheduler | pass/fail | ... |
| mcp sockets | pass/fail | ... |
| auth/proxyd | pass/fail | ... |
| agent runtime auth | pass/fail | ... |
| schema version | pass/fail | ... |
| diary (episodic) | pass/fail | ... |
| facts (knowledge) | pass/fail | ... |
| user profiles | pass/fail | ... |
| conversation archives | pass/fail | ... |
| memory coverage | pass/fail | ... |
| error log | pass/fail | ... |
| skill seeding | pass/fail | ... |
| dispatch discovery | pass/fail | ... |
| skill consistency | pass/fail | ... |
| solve wiring | pass/fail | ... |

**Summary**: <one line>
```

Route every proposed fix to `BUGS.md` per **Method** step 4 (cause → redesign →
sign-off) — never a symptom patch, never applied without sign-off. For a failure
that recurs across runs, record its count trend in the entry so a redesign can
be judged by whether it drives the class to zero.

**Never**: auto-fix, auto-commit.

---

## Known failure modes (from production)

| Symptom | Root cause | Fix |
|---------|-----------|-----|
| Entire stack crash-loops every ~15s | Service in compose references missing binary | Check `docker ps` for short-lived containers; read journalctl for `exec: "<name>": executable file not found` |
| Stalled typing indicator | Stack crashed mid-agent-run; `Typing(false)` never sent to teled | Fix crash loop; typing expires naturally in Telegram |
| Agent cursor stuck, no new container | `SendMessage` to dying container, `pendingMessages` not set | Fixed in d75f8b1 — rebuild + restart routd |
| Channel not registering after a stack restart | Adapter holds stale connection | `sudo docker restart arizuko_teled_${INSTANCE}` |
| Circuit breaker stuck open | 3+ consecutive container failures | Send a new message to the group to reset; check container logs |
| Agent responds "let me fix this now" then stops | Container killed mid-task by 5s idle timer after final output | User must re-send to trigger another run |
| Errored messages on a chat | Container timed out with no output, or stack crashed mid-run | Clear with `DELETE FROM messages WHERE part = '...' AND json_extract(attrs,'$.errored') = '1'` then restart |
| Migration version mismatch | New migration not applied to instance | Run migration manually or `arizuko run` to regenerate compose + restart |
| routd "connecting channels: count=0" | Adapters not yet registered | Wait 10s; if still 0, restart adapters |
| Agent ignores skills, responds generically | Solve not firing: CLAUDE.md not seeded, or the core package lacks `hooks/solve_nudge.py` | Re-seed group via `SetupGroup`; verify the installed core package carries the hook (check 20) |
| Skill exists but never matched by dispatch | Broken `description:` in SKILL.md frontmatter — awk can't parse it | Fix the YAML frontmatter: `description: >` followed by indented text on next line |
| Every agent says `Not logged in · Please run /login` | Generated `env/runed.env` omitted the operator model credential | Regenerate compose and recreate `runed`; verify check 9a before retrying turns |

---
