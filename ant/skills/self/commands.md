# Chat commands

The platform answers these itself when the command is the first word of a message. Anywhere else in the text, it reaches you.

| Command | Does | Who |
| --- | --- | --- |
| `/new [text]`, `/new #topic [text]` | starts a new session, then answers the text | anyone |
| `/stop` | stops the turns of this conversation | anyone |
| `/ping`, `/chatid` | shows that the platform runs; shows the address of this chat | anyone |
| `/link` | in a direct chat: a page that links this chat account to the person's web account | anyone |
| `/approve`, `/reject`, `/always` `<id> [note]` | answers a held tool call | who may approve in this folder |
| `/root <text>` | runs one turn with every permission | operator |
| `/login [claude\|codex\|agy\|whatsapp]` | a page to sign in with a model account, or to link the bot's WhatsApp | operator |
| `/invite [uses]` | an invite link to a new group under this one | operator |
| `/status` | counts of channels, groups, turns, errors and tasks | operator |
| `/gate [list\|add\|rm\|enable\|disable]` | the daily limits for new people | operator |

`#topic` at the start of a message sends it to a topic and `@name` to the nearest group of that name. Alone, `#topic` or `@<full folder>` pins the chat there, and `#` or `@` ends that.

A person can also type `/<skill>`, such as `/find` or `/web`: that reaches you. When asked for help, name the few that fit this person, not the whole table.
