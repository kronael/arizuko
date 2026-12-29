package tests

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const digestGather = "../packages/company-brain/skills/digest/scripts/gather_discord.py"

// gatherMcpc answers inspect_messages with row 1001 and the bot's row x1, which
// the platform knows as 1003, and fetch_history with rows 1001, 1002 and 1003,
// then 1000 on its second page: 1000 and 1002 are rows the local log never stored.
const gatherMcpc = `#!/usr/bin/env python3
import json, sys
args = sys.argv[1:]
if "tools-call" not in args:
    sys.exit(0)
tool = args[args.index("tools-call") + 1]
def row(i, t, attrs='sender="alice" sender_id="discord:user/9"'):
    return '<message id="%s" %s time="%s">text %s</message>' % (i, attrs, t, i)
bot = 'sender="agent" sender_id="discord:user/3"'
if tool == "inspect_messages":
    rows = [row("1001", "2026-11-06T10:00:00Z"), row("x1", "2026-11-06T10:30:00Z", bot + ' platform_id="1003" bot="true"')]
    res = {"messages": "\n".join(rows), "oldest": "2026-11-01T00:00:00Z"}
elif tool == "fetch_history":
    if any(arg.startswith("before:=") for arg in args):
        rows = [row("1000", "2026-11-06T09:30:00Z")]
        res = {"messages": "\n".join(rows), "oldest": "2026-11-06T09:30:00Z"}
        if 'before:="2026-11-06T09:30:00Z"' in args:
            res = {"messages": ""}
    else:
        rows = [row("1001", "2026-11-06T10:00:00Z"), row("1003", "2026-11-06T10:30:00Z", bot), row("1002", "2026-11-06T11:00:00Z")]
        res = {"messages": "\n".join(rows), "oldest": "2026-11-06T10:00:00Z"}
else:
    res = {"messages": ""}
print(json.dumps({"content": [{"text": json.dumps(res)}]}))
`

// A row only the platform holds reaches the digest, and a row both sources
// hold, by id or by the platform id of a bot row, is not doubled.
func TestDigestGatherMergesFetchHistory(t *testing.T) {
	home := t.TempDir()
	bin := filepath.Join(home, "bin")
	run := filepath.Join(home, "run")
	for _, dir := range []string{bin, run} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	files := map[string]string{
		filepath.Join(bin, "mcpc"): gatherMcpc,
		filepath.Join(home, "digest.toml"): "bot_user = \"discord:user/3\"\nagent_name = \"agent\"\n[humans]\n" +
			"[[channels]]\njid = \"discord:1/2\"\nname = \"general\"\nsignal = \"high\"\n",
		filepath.Join(run, "window.txt"): "START=2026-11-06T09:00:00Z\nEND=2026-11-07T09:00:00Z\n",
	}
	for path, body := range files {
		if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("python3", digestGather, run)
	cmd.Env = append(os.Environ(), "HOME="+home, "PATH="+bin+":"+os.Getenv("PATH"), "PYTHONDONTWRITEBYTECODE=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("gather: %v\n%s", err, out)
	}
	xml, err := os.ReadFile(filepath.Join(run, "main.xml"))
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(xml), `id="1001"`); n != 1 {
		t.Fatalf("row 1001 appears %d times, want 1:\n%s", n, xml)
	}
	for _, id := range []string{"1000", "1002"} {
		if !strings.Contains(string(xml), `id="`+id+`"`) {
			t.Fatalf("row %s, which only fetch_history holds, is missing:\n%s", id, xml)
		}
	}
	raw, err := os.ReadFile(filepath.Join(run, "channels.json"))
	if err != nil {
		t.Fatal(err)
	}
	var stats map[string]struct{ Fetched int }
	if err := json.Unmarshal(raw, &stats); err != nil {
		t.Fatal(err)
	}
	if got := stats["general"].Fetched; got != 4 {
		t.Fatalf("fetched %d rows, want 4: 1001, x1, 1000 and 1002, the bot row matched by platform_id:\n%s", got, raw)
	}
}
