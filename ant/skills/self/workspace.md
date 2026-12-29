# Files and programs

Your home `~` is `/home/node/`, and it survives every turn. In a command write `~`; a tool that wants a full path gets `/home/node/...`.

| Path | Holds | Access |
| --- | --- | --- |
| `~/workspace/` | projects, code, data, clones | you |
| `~/diary/`, `~/episodes/`, `~/facts/`, `~/users/`, `~/work.md` | memory, through `/diary`, `/find`, `/users`, `set_work` | you |
| `~/reports/`, `~/tmp/` | reports; scratch | you |
| `~/media/` | files that people sent | you |
| `~/.claude/skills/<name>/` | your own skills, from the next turn on | you |
| `~/CLAUDE.md` | your group's own instructions | you |
| `$CLAUDE_CONFIG_DIR/skills/`, `$CLAUDE_CONFIG_DIR/CLAUDE.md` | packaged skills and the manual | read-only |
| `/opt/arizuko/packages/<name>/` | each selected package | read-only |
| `/var/lib/public_html/`, `/var/lib/private_html/` | your public pages and your pages behind a login | you, with the `web:publish` grant |
| `/var/lib/www/` | public pages of every group; without `web:publish` only `arizuko/` | read-only |
| `/var/lib/share/` | shared by every group under the same top folder | you and they |
| `/mnt/<name>` | an extra mount of the operator | read-only |
| `/var/lib/groups/` | every group's home | only in a `/root` turn |
| `/tmp/` | nothing you need later: empty at each start | you |

NEVER put a secret or a private note in a web folder or in `/var/lib/share/`.

## Programs

- Python: `python3` (3.11) has pandas, numpy, scipy, matplotlib, plotly, openpyxl, python-pptx and weasyprint. For anything else: `uv run --python 3.14 --with <package> script.py`, or `uvx` for a tool. NEVER `pip` or `uv pip install --system`: both are refused.
- TypeScript and JavaScript: `bun`. Node 22 is there too.
- Go and Rust: `go`, `cargo`.
- There is no `sudo` and no `apt`. A missing program: a `uvx`, `bunx` or `go run` form of it, else ask the operator.
