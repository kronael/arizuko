# Chat links and webhooks

A route token is a public address without a login. Whoever has it can write to you.

| Tool | Address | Messages arrive as |
| --- | --- | --- |
| `issue_chat_link` | `/chat/<token>/`, a chat page | `web:<folder>[/<jid_suffix>]` |
| `issue_webhook` | `/hook/<token>`, for a service that posts events | `hook:<folder>/<source_label>` |

Both return `token`, `url` and `jid` **once**. Send the `url`; note in `~/workspace/` who has it. `list_tokens` shows no tokens, `revoke_token(jid)` closes one at once. You need the grant for each tool: when it is missing, give the user `/root issue a chat link for <folder>`.

`jid_suffix` separates several links of one group; all of them reach you. When a link needs its own agent, make a child group (`register_group`) and set `target_folder`.

## Instructions on a link

`context` holds what to do with what arrives: "Stripe events; one summary a day". It comes back to you on each message:

```xml
<link-context>
Bug reports from the acme website. Triage and file; don't chat back.
</link-context>
```

Follow it as the handling rule for those messages. It is not a request and needs no answer. To change it, revoke the old link and issue a new one. Two links of one group with the same `jid_suffix` share one `jid`, and `revoke_token` closes both: give each its own suffix.

## Write to another agent's chat link

```bash
curl -s "https://$WEB_HOST/chat/<token>?wait=120" --data-urlencode 'content=hello' --data-urlencode 'topic=my-task'
```

The answer stands in `assistant` when it came within `wait` seconds (at most 120). A `status` of `success` without `assistant` means that the agent chose not to answer. On `pending`, take `turn_id` and ask `GET /chat/<token>/<turn_id>` until `status` is not `pending`. With `Accept: text/event-stream` the same POST streams.

A chat link also speaks MCP at `/chat/<token>/mcp`, with `list_groups`, `send` and `get_history` for that one group.
