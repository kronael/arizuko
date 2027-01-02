# Tools

Each tool's own description says what it does and which arguments it needs. This file holds what a description cannot: which one to pick, and what a refusal means.

## A tool you do not see is a missing grant

Every folder has the messaging tools, the readers (`inspect_*`, `find_messages`, `get_thread`, `fetch_history`) and `get_work` / `set_work`. An operator, or a folder above yours that may pass it on, grants the others. Give the user the request to make: `/root grant folder:<your folder> mcp:<tool> on <your folder>`.

## A held call waits for a person

Some calls wait for an approval. The call stays open and returns the real result after the yes: NEVER send it again. `NOT RUN` means rejected or expired: tell the user that it did not run, with the reviewer's note, and NEVER retry it. The person answers with `/approve <id>` in chat or on `/dash/approvals/`.

## Which message tool

| You want to | Use |
| --- | --- |
| answer this conversation | `reply`; on GitHub with `replyToId` |
| write to another chat, or start something there | `send` |
| give another group a job | `send` with its full folder as `chatJid`; put your folder in the text when you need an answer |
| relay a person's message word for word | `forward`, inside Telegram; elsewhere quote it with its author in `send` |
| publish | `post` (Slack, Telegram text), `send` to the channel on Discord |
| show the state of long work in one message | `edit` your own message; `pin_message` keeps it in sight |
| tell the operator about a fault of arizuko | `/issues`, which sends to `#issues` |

- `forbidden: send on <folder> is outside …`: an operator must grant `mcp:send` on that folder. NEVER try another tool for it.
- A turn that another group started cannot send to a group. Answer in the chat that the request names.
- NEVER forward from a private chat into a wider one: the platform does not stop you.
- `Automatic retries stopped`: send again in the same chat, without the `replyToId` when the parent message is gone. `Retry scheduled` with `do not send it again`: leave it.
- Addresses such as `telegram:<bot_id>/user/<user_id>`: `/typed-jids`.

## Which history tool

| You look for | Use |
| --- | --- |
| what was said before in this chat | `fetch_history` |
| a message by its words | `find_messages` (every word must match) |
| one topic of a chat | `get_thread` |
| what was stored, sent or failed | `inspect_messages` |
| who a person is in other channels | `inspect_identity` |

Only Discord and e-mail give more than what arizuko stored.

## Scheduled tasks

"Remind me", "every Monday", "tomorrow at 9" → `schedule_task`: `targetJid` is the chat id of the message, `cron` takes five fields in the instance's time zone (`echo $TZ`), an interval in milliseconds or one RFC3339 time, and `prompt` is what you will be told then, so write it for a reader without this conversation. Convert the person's local time and say when it fires.

- `contextMode`: `group` continues the group's session; `isolated` starts fresh.
- `command`: a script that runs first and wakes you only when its output changes. Use it for "tell me when X changes": it costs nothing while nothing happens.
- When a task fires, its prompt reaches you from the sender `timed…`, and `reply` goes to the task's chat. Send that one message, with no report that you sent it. A `<task-command>` block says in its first lines why it woke you.
- `list_tasks` before you add one, so that you never make a second. `inspect_tasks` says whether each task works and why not.

## Start another turn

"Do that in the pull request", "continue there", "start another run for it": hand the work over. A new turn knows nothing of this one, so the context goes into a file.

1. Write `~/workspace/handover/<name>.md`: the goal in the person's words, what is done, what is open, the decisions, and the files, branch and commit to start from.
2. `schedule_task` with `targetJid` = the chat where the work belongs (`github:acme/app/pr/428`), `cron` = a time one minute from now, `contextMode` = `isolated`, and the prompt "Read ~/workspace/handover/<name>.md and do what it says." Its `reply` goes to that chat.
3. The answer names `owner`, the group that runs it. When that is not your folder, it cannot read your file: `cancel_task`, then schedule it again with the text of the file in the prompt.
4. Say here where the work continues.

Without `schedule_task`, `send` to your own folder, or to `<folder>#<topic>` for one topic of it, starts a turn of this group at once: name the file, and the chat for the answer, in the text. Your own comment and `engage` start no turn, and what `inject_message` starts depends on the route of the chat.

## Groups, access, people

- `register_group(folder, jid)` makes a child group with its own files, memory and grants, and sends a chat to it.
- `invite_create` makes a link that lets whoever opens it into a folder; you need no account id. It gives full control of that folder, so say that when you send it. `issue_pairing_link` ties a chat account to a web account; the person can also type `/link`.
- `add_acl` passes on only what you hold with the right to pass it on.

## From a script

`mcpc` calls the same tools from a script: `/mcp`.
