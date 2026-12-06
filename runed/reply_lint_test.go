package runed

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/kronael/arizuko/container"
	"github.com/kronael/arizuko/core"
	runedv1 "github.com/kronael/arizuko/runed/api/v1"
)

const replyHook = "reply_lint.py"

// The reply ceiling hook reaches the guest like the other core hooks.
func TestCorePackageShipsReplyLint(t *testing.T) {
	cfg, folders := renderWiring(t)
	if _, _, err := container.InstallPackage(cfg.ProjectRoot, "../ant", false); err != nil {
		t.Fatal(err)
	}
	turn, err := renderTurn(cfg, folders, runedv1.RunRequest{Folder: "main", Packages: []string{"core"}}, "test", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	guest := core.ContainerHome + "/.claude/hooks/" + replyHook
	if mount := findMount(turn.Mounts, guest); mount == nil || !mount.RO {
		t.Fatalf("reply hook not mounted read-only at %s", guest)
	}
}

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

// TestReplyLintLetsTheThirdTryThrough: a long reply is sometimes right, so after
// two denials in one turn the next try passes; a new user prompt starts again.
func TestReplyLintLetsTheThirdTryThrough(t *testing.T) {
	long := strings.Repeat("word ", 120)
	prompt := `{"type":"user","message":{"content":"explain"}}` + "\n"
	denied := `{"type":"user","message":{"content":[{"type":"tool_result","content":"Reply too long: 599 chars"}]}}` + "\n"
	try := func(transcript string) string {
		path := filepath.Join(t.TempDir(), "s.jsonl")
		if err := os.WriteFile(path, []byte(transcript), 0o644); err != nil {
			t.Fatal(err)
		}
		input, _ := json.Marshal(map[string]any{"tool_name": "mcp__arizuko__reply", "transcript_path": path,
			"tool_input": map[string]any{"text": long}})
		return runReplyHook(t, string(input))
	}
	if got := try(prompt + denied); !strings.Contains(got, "Denial 2 of 2") {
		t.Errorf("one earlier denial: want the second denial, got %q", got)
	}
	if got := try(prompt + denied + denied); got != "" {
		t.Errorf("two earlier denials: the third try must pass, got %q", got)
	}
	if got := try(prompt + denied + denied + prompt); !strings.Contains(got, "Denial 1 of 2") {
		t.Errorf("a new prompt starts the count again: %q", got)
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
	send := func(text string) string {
		return runReplyHook(t, replyInput(t, "mcp__arizuko__reply", map[string]any{"chatJid": "discord:1/2", "text": text}))
	}

	long := strings.Repeat("word ", 120)
	reason := reasonOf(send(long))
	if !strings.Contains(reason, "599 chars / 1 lines") || !strings.Contains(reason, "ewrite it shorter") {
		t.Errorf("deny reason lacks the measured counts or the instruction: %q", reason)
	}
	if !strings.Contains(reason, "every fact, link and number") {
		t.Errorf("deny reason must say to keep every fact, link and number: %q", reason)
	}
	if !strings.Contains(reasonOf(send("a\nb\nc\nd\ne\nf\ng")), "7 lines") {
		t.Error("seven short lines must be denied on the line count")
	}
	if !strings.Contains(reasonOf(runReplyHook(t, replyInput(t, "mcp__arizuko__send", map[string]any{"text": long}))), "chars") {
		t.Error("send must be linted like reply")
	}

	if out := send("short answer"); out != "" {
		t.Errorf("under the ceiling must stay silent: %q", out)
	}
	if out := send(strings.Repeat("x", 500)); out != "" {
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
			"tool_input":      map[string]any{"text": strings.Repeat("x", 5000)}})
		reason := regexp.MustCompile(`ceiling (\d+) chars / (\d+) lines for grade (\w+)`).FindStringSubmatch(runReplyHook(t, string(input)))
		if reason == nil || reason[3] != grade {
			t.Fatalf("%s: deny reason does not state the ceiling and grade: %v", grade, reason)
		}
		chars := reason[1]
		if len(chars) > 3 {
			chars = chars[:len(chars)-3] + "," + chars[len(chars)-3:]
		}
		stated := regexp.MustCompile(`(^|[^\d,])` + regexp.QuoteMeta(chars) + `( chars)? / ` + reason[2] + `\b`)
		if !stated.Match(manual) {
			t.Errorf("ant/CLAUDE.md does not state %s chars / %s lines, the %s ceiling reply_lint.py enforces", chars, reason[2], grade)
		}
	}
}
