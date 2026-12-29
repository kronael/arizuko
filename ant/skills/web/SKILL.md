---
name: web
description: >
  Publish pages, sites and small web apps of this group — public or behind a
  login. USE for "build a page", "deploy this site", "publish a dashboard",
  "show my web", "is my page live", index.html, static sites. NOT for the
  getting-started page (use howto), a research page (use hub) or a REST API
  (use software).
user-invocable: true
---

# Web

A file you write into a web folder is live at once. There is no build, no server to start and no compiler: ship HTML, CSS and JavaScript that a browser runs as it is.

| Folder | Address | Who sees it |
| --- | --- | --- |
| `/var/lib/public_html/<app>/` | `https://$WEB_HOST/pub/$ARIZUKO_GROUP_FOLDER/<app>/` | everyone |
| `/var/lib/private_html/<app>/` | `https://$WEB_HOST/priv/$ARIZUKO_GROUP_FOLDER/<app>/` | people with a login and access to this folder |

## Make a page

1. Read `/var/lib/public_html/CLAUDE.md` and the `CLAUDE.md` of the folder you write into, when they exist: they name the style sheet and the page shape. A site without a style of its own can link `/pub/arizuko/assets/hub.css`.
2. Write `<app>/index.html`. A page is read on a phone first (the manual's § Images are read on a phone).
3. Add it to the list in `/var/lib/public_html/index.html`; take it off when you remove the page.
4. Check it (below), then send the full URL and one line on what it is.

Put only what the page serves into a web folder. Everything there is public, `.git` clones and notes too: keep those in `~/workspace/` and link to the source. Child groups have their folder inside yours (`acme/support` → `/pub/acme/support/`), so NEVER use a child's name for an app.

What other groups publish: `ls /var/lib/www/` (read-only).

## Check before you send the link

```bash
curl -sI "https://$WEB_HOST/pub/$ARIZUKO_GROUP_FOLDER/myapp/" | grep -iE '^HTTP|^location'
```

| Answer | Meaning |
| --- | --- |
| 200 on `/pub/` | live |
| 303 to `/auth/login` on `/priv/` | the login guards the address. It answers so for a missing file too, so check with `ls` that the file is there |
| 404 | the file is not where you think. Do not send the link |
| 302 to another path | the file is fine; a web route sends the address elsewhere. NEVER move the file and NEVER try other addresses: report the target and ask an operator to change that route (`list_web_routes`) |
| 403 on every path | your network does not allow this host (`self/egress.md`); say that you could not check |

## Keep versions

`.git` in a web folder is public, so keep the history outside of it. Once:

```bash
git init --bare ~/workspace/web.git
printf '%s\n' node_modules/ .cache/ '*.log' > ~/workspace/web.git/info/exclude
git --git-dir="$HOME/workspace/web.git" config user.name "$ARIZUKO_GROUP_FOLDER"
git --git-dir="$HOME/workspace/web.git" config user.email agent@localhost
```

After each change you have checked:

```bash
git --git-dir="$HOME/workspace/web.git" --work-tree=/var/lib/public_html add <app>
git --git-dir="$HOME/workspace/web.git" --work-tree=/var/lib/public_html commit -m '<what changed>'
```

Add `index.html` too when you changed it. For the pages behind a login use `private.git` and `/var/lib/private_html`.

## The web folder is missing

Then your group lacks the `web:publish` grant. It is no broken mount: NEVER ask for a `chown` and NEVER look for another place. A grant on a parent folder does not cover you. Send this:

> I need `web:publish` on `<your folder>`. Ask an operator to send: `/root grant folder:<your folder> web:publish on <your folder>`

## A chat on the page

`issue_chat_link` gives a public chat page to link or to frame; a page of your own can call the same address (`self/chat-link.md`).
