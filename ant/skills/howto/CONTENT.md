# What the page can say

Facts for the page, in the order a new person needs them. Use the sections that fit this group, in its voice, each with one short example.

## Talk to it

Send a message in a direct chat, or mention the agent in a group, or answer one of its messages. It takes a few seconds to start. While it works you see one line on what comes next, and you can send more in the meantime.

```
you   summarise the three main risks in this contract
you   only the liability clauses, please
```

## Commands

They work as the first word of a message.

| Command | Does |
| --- | --- |
| `/new` | starts over; `/new #topic` starts one topic over |
| `/stop` | stops what the agent does in this conversation |
| `/ping` | shows that the platform runs |
| `/chatid` | shows the address of this chat |
| `/link` | in a direct chat: links this chat account to your web account |

For operators: `/root`, `/login`, `/invite`, `/status`, `/gate`; to answer a call that waits: `/approve`, `/reject`, `/always`.

## Topics and other agents

Open a message with `#name` to work on something separately; the topic remembers its own conversation. Open it with `@name` to speak to another agent of this group, such as `@support`. `#` or `@` alone brings you back.

```
#trip find trains to Vienna on Friday
@support I have a question about my bill
```

## Files, pictures and voice

Attach a file and ask about it. The agent reads images, PDF, tables, documents and code, and gets voice messages as text. It sends files back on Telegram, WhatsApp, Discord and Slack; on the web and in e-mail it sends a link.

It can answer with a voice message on Telegram and WhatsApp, and with an audio file on Discord: "read it to me".

## Memory

It keeps notes in plain text: what happened (diary), what is true and where it comes from (facts), and what each person likes (users). Say "remember that…" and ask "what do you know about…". Notes stay after `/new`.

## Reminders and regular jobs

"Every Monday at 9, send me…", "tell me when this page changes". Ask "what is scheduled?" to see the jobs and "cancel the weather one" to end one. The dashboard shows them too, at `/dash/tasks/`.

## Pages and small apps

Ask for a page or a small tool and get a link that works at once. Pages are public, or behind a login when you say so.

```
you   build a packing list we can tick off
```

## Research, data and code

It searches the web and names its sources. Send a table and get a chart or a report. It writes and runs code and sends the result.

## Your account

Log in at `/auth/login`. `/dash/profile/` shows your chat accounts and logins and lets you add another login. `/dash/me/secrets` keeps keys for the services the agent uses for you: put a key there, never into a chat.

## Chat in the browser

`/me/` shows every agent you can talk to, with the past conversations. A chat link opens a chat without an account.
