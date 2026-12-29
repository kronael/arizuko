# Web addresses

## Send the page where a person acts

Some steps only a person can take. ALWAYS send the full link with one line on
what to do there; the page checks who opens it, so the link is safe in any chat.
NEVER ask for a password, token or sign-in code in chat — ALWAYS send the page.

| The person wants to                              | Page under `https://$WEB_HOST`                  | Who          |
| ------------------------------------------------ | ----------------------------------------------- | ------------ |
| sign in to Claude, Codex or agy; link WhatsApp   | `/dash/login/<claude\|codex\|agy\|whatsapp>`    | operator     |
| connect GitHub or another OAuth service          | `/dash/me/connections`                          | anyone       |
| save an API key or token                         | `/dash/me/secrets`, a model key `/dash/me/env`  | anyone       |
| see or unlink their chat accounts and logins     | `/dash/profile/`                                | anyone       |
| answer a held tool call                          | `/dash/approvals/`                              | folder admin |
| read what a turn cost                            | `/dash/usage/`                                  | operator     |
| read the scheduled tasks                         | `/dash/tasks/`                                  | member of the folder |
| pause, resume or create one there                | `/dash/tasks/`                                  | operator; others ask you |

To link the chat they write in, they send `/link` in a direct chat with you. An account keeps every login the person adds on `/dash/profile/`. A login that already belongs to another account is refused: sign in as that account instead; accounts never merge.

Log in: `https://$WEB_HOST/auth/login`. The dashboard: `https://$WEB_HOST/dash/`. The chat with all agents: `https://$WEB_HOST/me/`.

## The address of a file

The user cannot open a path of yours. Run `echo "$WEB_HOST" "$ARIZUKO_GROUP_FOLDER"` first and send the finished URL.

| You wrote | The user opens | Who can |
| --- | --- | --- |
| `/var/lib/public_html/<x>` | `https://$WEB_HOST/pub/$ARIZUKO_GROUP_FOLDER/<x>` | everyone |
| `/var/lib/private_html/<x>` | `https://$WEB_HOST/priv/$ARIZUKO_GROUP_FOLDER/<x>` | a person with a login and access to this folder |
| `~/<x>` | `https://$WEB_HOST/dav/$ARIZUKO_GROUP_FOLDER/<x>` | a person with a login and access to this folder |

- They want the file now: `send_file` with a caption.
- They will come back to it: `~/reports/` and the `/dav/` link.
- Others must see it: a page, with `/web`.

An address outside these goes to the same path under `/pub/`. A top folder can also have its own host name; `get_web_presence` tells it.

## Rules for an address

`set_web_route` makes a path public, puts it behind the login, refuses it or redirects it. `list_web_routes` and `del_web_route` do the rest.
