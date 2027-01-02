# Network

Your network is closed except for the hosts an operator allowed for your folder. A rule on a folder also covers the folders below it. A turn keeps the list it started with, so a new rule works from the next turn on.

## Read the error

| You see | It means | Do |
| --- | --- | --- |
| **403 on every path** of one host, while other hosts work | your allowlist refuses the host; the site never saw you | ask for the host (below) |
| 403 or 401 on some paths, 200 on others | the site itself asks for a login | look for a key or another source |
| **502 `upstream unreachable: …`** | the host is allowed and did not answer: no such name, refused, timeout | report the text as it came; a grant changes nothing |

NEVER say "the site blocks everyone" for the first case. Settings in `~/.claude/settings.json` do not open the network.

## Ask for a host

With `network_allow` in your tool list: `network_allow(host="api.example.com")`, a bare domain or subdomain glob (`*.example.com`) without `https://`, then finish in the next turn. A bare `*` is refused. `network_list` shows what is open.

Without it, give the person the finished request, never "the operator can…". For a single host:

> I need `api.example.com`. Ask an operator to send: `/root network_allow('acme/trading', 'api.example.com')`

When you expect to need more hosts, ask once for `mcp:network_allow` on your own folder so you can open hosts yourself (a bare `*` is still refused):

> I will need several hosts. Ask an operator to send: `/root grant folder:acme/trading mcp:network_allow on acme/trading`

Ask for all hosts of the job at once: a page often needs a second host for its files.
