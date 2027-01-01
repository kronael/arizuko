package runed

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/kronael/arizuko/ipc"
)

const replyHook = "reply_lint.py"

// runReplyHook feeds the hook one stdin payload and returns its stdout.
func runReplyHook(t *testing.T, input string) string {
	t.Helper()
	cmd := exec.Command("python3", "../ant/hooks/"+replyHook)
	cmd.Stdin = strings.NewReader(input)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("hook exited non-zero (2 would block the call): %v", err)
	}
	return string(out)
}

func replyInput(t *testing.T, tool string, args map[string]any) string {
	t.Helper()
	input, err := json.Marshal(map[string]any{"hook_event_name": "PreToolUse", "tool_name": tool, "tool_input": args})
	if err != nil {
		t.Fatal(err)
	}
	return string(input)
}

// keyOf returns the one-time key a deny reason names.
func keyOf(t *testing.T, out string) string {
	t.Helper()
	key := regexp.MustCompile(`(?:override|keep the type) with ([0-9a-f]{8})"`).FindStringSubmatch(out)
	if key == nil {
		t.Fatalf("no override key in %q", out)
	}
	return key[1]
}

// TestReplyLintOverrideKey: a long reply is sometimes right, so a denial names a
// one-time key. A resend whose first line is `override with <key>` goes through
// with that line removed, up to three times the ceiling; past that a second key
// passes any length.
func TestReplyLintOverrideKey(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	send := func(text string) string {
		return runReplyHook(t, replyInput(t, "mcp__arizuko__reply", map[string]any{"chatJid": "discord:1/2", "output_type": "plain", "text": text}))
	}
	delivered := func(out string) map[string]any {
		t.Helper()
		var reply struct {
			Output struct {
				Decision string         `json:"permissionDecision"`
				Input    map[string]any `json:"updatedInput"`
			} `json:"hookSpecificOutput"`
		}
		if err := json.Unmarshal([]byte(out), &reply); err != nil || reply.Output.Decision != "allow" {
			t.Fatalf("not an allow with updatedInput: %q %v", out, err)
		}
		return reply.Output.Input
	}
	long := strings.Repeat("word ", 120)

	key := keyOf(t, send(long))
	input := delivered(send("override with " + key + "\n\n" + long))
	if input["text"] != long || input["chatJid"] != "discord:1/2" {
		t.Errorf("the key line must be removed and the rest of the input kept: %v", input)
	}
	if !strings.Contains(send("override with "+key+"\n"+long), "Reply too long") {
		t.Error("a key covers one call")
	}

	key = keyOf(t, send(long))
	if out := send("override with " + key + "\n" + strings.Repeat("word ", 240)); delivered(out)["text"] == nil {
		t.Error("the first key must pass three times the ceiling")
	}
	key = keyOf(t, send(long))
	huge := strings.Repeat("word ", 1000)
	out := send("override with " + key + "\n" + huge)
	if !strings.Contains(out, "ceiling 240 words / 18 lines") {
		t.Errorf("past three times the ceiling the resend is denied: %q", out)
	}
	if delivered(send("override with " + keyOf(t, out) + "\n" + huge))["text"] != huge {
		t.Error("the second key must pass any length")
	}

	garbled := filepath.Join(t.TempDir(), "s.jsonl")
	if err := os.WriteFile(garbled, []byte("[]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	key = keyOf(t, send(long))
	resent, _ := json.Marshal(map[string]any{"tool_name": "mcp__arizuko__reply", "transcript_path": garbled,
		"tool_input": map[string]any{"output_type": "plain", "text": "override with " + key + "\n" + long}})
	if delivered(runReplyHook(t, string(resent)))["text"] != long {
		t.Error("a transcript the hook cannot read must not deliver the key line")
	}

	key = keyOf(t, send(long))
	if !strings.Contains(send("override with deadbeef\n"+long), "Reply too long") {
		t.Error("a wrong key must be denied")
	}
	if !strings.Contains(send("override with "+key+"\n"+long), "Reply too long") {
		t.Error("a wrong key spends the issued one")
	}
}

// A spent or unknown override key grants no lift and is still stripped before
// delivery so internal hook directives never reach chat.
func TestReplyLintStripsSpentOrUnknownOverrideLine(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	send := func(text string) string {
		return runReplyHook(t, replyInput(t, "mcp__arizuko__reply", map[string]any{"chatJid": "discord:1/2", "output_type": "plain", "text": text}))
	}
	long := strings.Repeat("word ", 120)

	key := keyOf(t, send(long))
	if out := send("override with " + key + "\n" + long); !strings.Contains(out, `"allow"`) {
		t.Fatalf("first use of valid key must pass: %q", out)
	}
	spent := send("override with " + key + "\nShort reply.")
	if !strings.Contains(spent, `"allow"`) || !strings.Contains(spent, `"updatedInput"`) || !strings.Contains(spent, "Short reply.") || strings.Contains(spent, "override with") {
		t.Errorf("spent override key line leaked or was not stripped: %q", spent)
	}

	for _, prefix := range []string{"override with deadbeef\n", "keep the type with deadbeef\n"} {
		out := send(prefix + "Short reply.")
		if !strings.Contains(out, `"allow"`) || !strings.Contains(out, `"updatedInput"`) || !strings.Contains(out, "Short reply.") || strings.Contains(out, strings.TrimSpace(prefix)) {
			t.Errorf("unknown key prefix %q leaked or was not stripped: %q", prefix, out)
		}
	}

	if out := send("override with deadbeef\n" + strings.Repeat("word ", 200)); !strings.Contains(out, "Reply too long") {
		t.Errorf("unknown key must not lift the ceiling: %q", out)
	}
}

// TestReplyLintCountsFromTheOverride: a reply delivered under a key closes the
// turn's count, so a later short reply is not denied for the long one.
func TestReplyLintCountsFromTheOverride(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	long := strings.Repeat("word ", 120)
	try := func(earlier string) string {
		path := turnTranscript(t, "alice", strings.Repeat("the build ran fine today ", 6))
		sent, _ := json.Marshal(map[string]any{"type": "assistant", "message": map[string]any{"content": []any{
			map[string]any{"type": "tool_use", "id": "t1", "name": "mcp__arizuko__reply", "input": map[string]any{"output_type": "plain", "text": earlier}}}}})
		result, _ := json.Marshal(map[string]any{"type": "user", "message": map[string]any{"content": []any{
			map[string]any{"type": "tool_result", "tool_use_id": "t1", "content": "sent"}}}})
		f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.Write(append(append(sent, '\n'), append(result, '\n')...))
		f.Close()
		input, _ := json.Marshal(map[string]any{"tool_name": "mcp__arizuko__reply", "transcript_path": path,
			"tool_input": map[string]any{"output_type": "plain", "text": "one more short line"}})
		return runReplyHook(t, string(input))
	}
	if !strings.Contains(try(long), "124 words / 2 lines in this turn") {
		t.Error("an earlier long reply counts toward the turn")
	}
	if out := try("override with 0123abcd\n" + long); out != "" {
		t.Errorf("a reply delivered under a key closes the count: %q", out)
	}
}

func TestReplyLintScript(t *testing.T) {
	reasonOf := func(out string) string {
		t.Helper()
		var reply struct {
			Output struct {
				Event    string `json:"hookEventName"`
				Decision string `json:"permissionDecision"`
				Reason   string `json:"permissionDecisionReason"`
			} `json:"hookSpecificOutput"`
		}
		if err := json.Unmarshal([]byte(out), &reply); err != nil || reply.Output.Event != "PreToolUse" || reply.Output.Decision != "deny" {
			t.Fatalf("not a PreToolUse deny: %q %v", out, err)
		}
		return reply.Output.Reason
	}
	t.Setenv("HOME", t.TempDir())
	send := func(text string) string {
		return runReplyHook(t, replyInput(t, "mcp__arizuko__reply", map[string]any{"chatJid": "discord:1/2", "output_type": "plain", "text": text}))
	}

	long := strings.Repeat("word ", 120)
	reason := reasonOf(send(long))
	if !strings.Contains(reason, "120 words / 1 lines") || !strings.Contains(reason, "ewrite it shorter") {
		t.Errorf("deny reason lacks the measured counts or the instruction: %q", reason)
	}
	if !strings.Contains(reason, "every fact, link and number") {
		t.Errorf("deny reason must say to keep every fact, link and number: %q", reason)
	}
	if !strings.Contains(reasonOf(send("a\nb\nc\nd\ne\nf\ng")), "7 lines") {
		t.Error("seven short lines must be denied on the line count")
	}
	if !strings.Contains(reasonOf(runReplyHook(t, replyInput(t, "mcp__arizuko__send", map[string]any{"output_type": "plain", "text": long}))), "words") {
		t.Error("send must be linted like reply")
	}

	if out := send("short answer"); out != "" {
		t.Errorf("under the ceiling must stay silent: %q", out)
	}
	if out := send(strings.Repeat("x ", 80)); out != "" {
		t.Errorf("exactly the ceiling must stay silent: %q", out)
	}
	fenced := "see:\n```go\n" + strings.Repeat("code line\n", 40) + "```\ndone"
	if out := send(fenced); out != "" {
		t.Errorf("a code fence must not count: %q", out)
	}
	if out := send("see:\n```\n" + strings.Repeat("code line\n", 40)); out != "" {
		t.Errorf("an unclosed code fence must not count: %q", out)
	}
	if out := runReplyHook(t, replyInput(t, "mcp__arizuko__send_file", map[string]any{"caption": long})); out != "" {
		t.Errorf("a file caption is not linted: %q", out)
	}

	for _, garbage := range []string{"", "not json", "[]", "null", `{"tool_input":null}`, `{"tool_input":"x"}`, `{"tool_input":{"text":7}}`, `{"tool_input":{"text":null}}`} {
		if out := runReplyHook(t, garbage); out != "" {
			t.Errorf("garbage stdin %q must produce no output: %q", garbage, out)
		}
	}
}

// The declared output type selects what the text must hold before delivery;
// plain has no check. A missing or unknown type is refused with the
// list, and a group folder or #issues is no reader's chat.
func TestReplyLintChecksTheDeclaredType(t *testing.T) {
	if out := runReplyHook(t, replyInput(t, "mcp__arizuko__reply", map[string]any{"chatJid": "discord:1/2", "text": "Done."})); !strings.Contains(out, "one of "+strings.Join(ipc.OutputTypes, ", ")+".") {
		t.Errorf("the hook and the tool schema offer different types: %q, schema %v", out, ipc.OutputTypes)
	}
	t.Setenv("HOME", t.TempDir())
	for name, c := range map[string]struct{ kind, jid, text, deny string }{
		"plain passes":                 {"plain", "discord:1/2", "Done.", ""},
		"factual with a link":          {"factual", "discord:1/2", "Live since noon: https://example.com/status", ""},
		"factual with a line":          {"factual", "discord:1/2", "The timeout is 30 s, routd/loop.go:96", ""},
		"factual with a date":          {"factual", "discord:1/2", "You asked for it on 2026-12-01.", ""},
		"factual, unverified":          {"factual", "discord:1/2", "Unverified: the log I can read stops on Monday.", ""},
		"factual without a source":     {"factual", "discord:1/2", "The deploy finished and everything works.", "name its source"},
		"correction, both halves":      {"correction", "discord:1/2", "I was wrong: the port is 8080, compose.yml:12", ""},
		"correction without the error": {"correction", "discord:1/2", "The port is 8080, compose.yml:12", "was wrong"},
		"correction without a source":  {"correction", "discord:1/2", "I was wrong, the port is 8080.", "name its source"},
		"decision with one pick":       {"decision", "discord:1/2", "I recommend SQLite; the load is 3 writes a second, source: metrics page.", ""},
		"decision without a pick":      {"decision", "discord:1/2", "SQLite and Postgres both work, source: metrics page.", "one recommendation"},
		"no type":                      {"", "discord:1/2", "Done.", "plain, factual, correction, decision"},
		"unknown type":                 {"essay", "discord:1/2", "Done.", "plain, factual, correction, decision"},
		"a group folder":               {"", "atlas/support", "Take this over.", ""},
		"an issue notice":              {"", "#issues", "- [x] broken", ""},
	} {
		args := map[string]any{"chatJid": c.jid, "text": c.text}
		if c.kind != "" {
			args["output_type"] = c.kind
		}
		out := runReplyHook(t, replyInput(t, "mcp__arizuko__send", args))
		if (out == "") != (c.deny == "") || !strings.Contains(out, c.deny) {
			t.Errorf("%s: hook answered %q, want it to hold %q", name, out, c.deny)
		}
	}
}

// A pattern can miss a good reply, so a failed check names a key and the resend
// passes without the key line. A wrong type has no key: naming a type is the fix.
func TestReplyLintTypeCheckHasAKey(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	args := map[string]any{"chatJid": "discord:1/2", "output_type": "factual", "text": "The moon is far."}
	args["text"] = "keep the type with " + keyOf(t, runReplyHook(t, replyInput(t, "mcp__arizuko__reply", args))) + "\nThe moon is far."
	if out := runReplyHook(t, replyInput(t, "mcp__arizuko__reply", args)); !strings.Contains(out, `"allow"`) || strings.Contains(out, "keep the type") {
		t.Fatalf("resend under the key: %q", out)
	}
	delete(args, "output_type")
	args["text"] = "The moon is far."
	if out := runReplyHook(t, replyInput(t, "mcp__arizuko__reply", args)); strings.Contains(out, "keep the type") {
		t.Fatalf("a missing type offers a key: %q", out)
	}
}

// The two denials do not lift each other: the key of one leaves the other check.
func TestReplyLintKeysLiftOnlyTheirCheck(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	send := func(kind, key, text string) string {
		if key != "" {
			text = "override with " + key + "\n" + text
		}
		return runReplyHook(t, replyInput(t, "mcp__arizuko__reply", map[string]any{"chatJid": "discord:1/2", "output_type": kind, "text": text}))
	}
	long := strings.TrimSpace(strings.Repeat("word ", 200))
	out := send("factual", keyOf(t, send("factual", "", long)), long)
	if !strings.Contains(out, "Reply too long") {
		t.Fatalf("the type key lifted the ceiling: %q", out)
	}
	if out = send("factual", keyOf(t, out), long); !strings.Contains(out, `"allow"`) {
		t.Fatalf("both keys spent, still refused: %q", out)
	}
	out = send("nonsense", keyOf(t, send("plain", "", long)), long)
	if !strings.Contains(out, "Reply type") {
		t.Fatalf("the length key let an unknown type through: %q", out)
	}
}

// turnTranscript writes a transcript whose turn prompt is one routd <message>
// from sender with text, and returns its path.
func turnTranscript(t *testing.T, sender, text string) string {
	t.Helper()
	prompt := `<messages>` + "\n" + `<message id="1" sender="` + sender + `" time="2026-12-06T10:00:00Z" ago="now" platform="discord">` +
		text + "</message>\n</messages>"
	line, err := json.Marshal(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": prompt}})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "s.jsonl")
	if err := os.WriteFile(path, append(line, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// The ceiling the hook enforces for each grade is the one the manual states.
func TestReplyLintCeilingMatchesManual(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	manual, err := os.ReadFile("../ant/CLAUDE.md")
	if err != nil {
		t.Fatal(err)
	}
	for grade, trigger := range map[string]string{
		"short":  "is rsa broken now?",
		"normal": strings.Repeat("the build ran fine today ", 6),
		"asked":  "explain the dispatch loop",
	} {
		input, _ := json.Marshal(map[string]any{"tool_name": "mcp__arizuko__reply",
			"transcript_path": turnTranscript(t, "alice", trigger),
			"tool_input":      map[string]any{"output_type": "plain", "text": strings.Repeat("x ", 5000)}})
		reason := regexp.MustCompile(`ceiling (\d+) words / (\d+) lines for grade (\w+)`).FindStringSubmatch(runReplyHook(t, string(input)))
		if reason == nil || reason[3] != grade {
			t.Fatalf("%s: deny reason does not state the ceiling and grade: %v", grade, reason)
		}
		stated := regexp.MustCompile(`(^|[^\d,])` + reason[1] + `( words)? / ` + reason[2] + `\b`)
		if !stated.Match(manual) {
			t.Errorf("ant/CLAUDE.md does not state %s words / %s lines, the %s ceiling reply_lint.py enforces", reason[1], reason[2], grade)
		}
	}
}
