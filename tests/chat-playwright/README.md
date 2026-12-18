# chat-playwright

Browser coverage of the web chat: the signed-in page at `/me/` and the guest
page at `/chat/<token>/`. Every case runs at 1440 × 900 (`desktop`) and
375 × 812 (`phone`). The cases are the chat rows of the baseline's play-test
list, named by their ids (`PT-chat-1`, `PT-sess-2`, …).

## What runs

`global-setup.ts` builds routd, webd, dashd and `stack/`, then starts `stack`,
which brings up on this host:

- a store container, started by the same helper the store tests use and removed
  when the stack stops (`docker`, or `sudo docker` for a non-root user);
- the real `routd`, `webd` and `dashd` binaries on free ports;
- `runed_stub.py`, a runed that answers turns with no model, by driving routd's
  per-turn MCP socket the way an agent does;
- a small front that sends `/dash/` to dashd and the rest to webd, as proxyd does.

The stub picks its behaviour from a word in the message: `slow` (four progress
lines over about 16 s), `fail`, `flaky` (fails once per text, then answers),
`crash` (HTTP 500), `long` (markdown with a table, code and a 160-character
token), `twice`, `silent`. `POST /v1/runs/stop` ends the live runs of a folder
or of one turn.

People are named by the `X-User-Sub` header, which webd and dashd trust when no
authd is configured: `op` and `google:op` (operator), `alice` (`interact` on
`atlas` and `atlas/search`), `newbie` (no grant), and a guest with the atlas
chat token. Agents: `atlas`, `atlas/search`, `bistro`, `main`. Two seeded
conversations of `atlas`: `history120` (120 messages) and `read60`.

## Run

```bash
cd tests/chat-playwright
npm install
PLAYWRIGHT_BROWSERS_PATH=$HOME/.cache/ms-playwright npx playwright install chromium   # once
PLAYWRIGHT_BROWSERS_PATH=$HOME/.cache/ms-playwright npx playwright test
npx playwright test --project=phone chat.spec     # one width, one file
CHAT_SCHEME=dark npx playwright test              # prefers-color-scheme: dark
```

Specs: `files.spec.ts` (attachments; the stack runs with `MEDIA_ENABLED=true` and a 1 MiB cap), `chat.spec.ts` (signed in), `guest.spec.ts` (guest link), `hardening.spec.ts`
(races, drafts, paging, recovery). The stack also seeds `notices40`, `ties75`, `retry2`
and `shared` for them.

## Cases that wait for routd step 2

`PT-sess-2` (a second conversation answers while the first runs) and
`PT-stop-2` (`/stop` in one conversation leaves another running) need routd to
run each web conversation as its own turn. They skip unless
`routd/dispatch_topics_test.go` exists.

## Limits

- No authd runs, so routd's sender-scheme guard, which acts on a verified
  service principal, is not in the path; `routd/sender_scheme_test.go` pins it.
  PT-chat-1 covers the page and the `google:op` sub through webd and routd.
- PT-auth-2 (login redirect) needs a live OAuth provider and is not here.
- A failed send is made with a routed 502 in the browser. The server's 502 JSON
  is pinned in `webd/api_test.go`.
