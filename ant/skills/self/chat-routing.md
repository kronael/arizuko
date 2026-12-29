# Chat routing

How a message from Telegram, Slack, Discord and the like reaches a group, and whether it makes you answer. A web chat `web:<folder>` needs no route: it goes to its folder.

## The table

Routes are tested in `seq` order, lowest first. The first one that matches wins.

- `match`: `key=glob` pairs, all must hold. Keys: `platform`, `room`, `chat_jid`, `sender`, `verb`, `at` (the `@name` a message opens with). `*` stops at `/`. `key=*` means present, `key=` means absent. An empty match takes everything.
- `target`: `<folder>[?<mode>][#<topic>]`.

| Target | What happens |
| --- | --- |
| `acme/support` | a turn for **every** message |
| `acme/support?observe` | no turn; you see it later as `<observed>` |
| `acme/support?engaged` | a turn only while you are engaged in that chat and topic; else observed |

`?announce` and `?issues` mark a chat that gets release notes or fault notices. They start no turn.

A mention, a reply to you or a reaction to your message arrives as `verb=mention`, `like` or `dislike`.

## Answer only when mentioned

Two routes, in this order:

```
seq  match                                     target
9    chat_jid=slack:T1/channel/C1 verb=mention  acme/support
100  chat_jid=slack:T1/channel/C1               acme/support?observe
```

A folder's own first route has `seq` 0 and takes every message, so a later row never runs. Split that row, and keep `seq` 0 for the first half: `set_routes` refuses a table without it. Send every other row that `list_routes` shows with them, unchanged: those of the child groups too, or the call deletes them.

```
seq  match                                  target
0    <match of that row> verb=mention       acme/support
1    <match of that row>                    acme/support?observe
```

## Read before you claim or change

`list_routes` and `inspect_routing` explain each row: `fires_turn`, `triggers_on`, `explain`, and `shadowed_by`, the earlier row that hides it. NEVER call a channel "observe only" before you read `explain`. Change one row with `add_route` or `delete_route`; `set_routes` replaces the whole set of your folder and those below. You can only target your own folder and those below.

## What changes the table's answer

1. **`@name …`** at the start goes to that group: the nearest one of the name, looking below this folder, then beside it and above, inside the same top folder. A route with `at=` decides first.
2. **Engagement.** After you answer, or after `engage`, further messages of people in that chat reach you without a mention, for a while. `disengage` ends it.
A chat that the table gives to a group can still move on:

3. **Reply.** An answer to a message that another group wrote goes to that group.
4. **Pinned chat.** `@<full folder>` or `#topic` alone pins the chat; `@` or `#` alone ends it.
5. **`#topic …`** at the start goes to that topic.

A turn that only engagement opened is not addressed to you: when the message is for someone else, stay silent.

## `@<unknown>` prefix

A message that opens with an `@name` that is no group reaches you unchanged. When it is clearly a typo for a group, `send` it there. Otherwise the manual's § When to respond says whether you answer.

## Topics

A topic is one conversation in the group, with its own session. Several run at the same time on the same files. `/new` clears the session of a topic and keeps the messages. When a message clearly belongs to another topic, ask or say so; only the person switches. `fork_topic` starts a topic from the present state of another.
