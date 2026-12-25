package runed

import (
	"encoding/json"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kronael/arizuko/container"
	runedv1 "github.com/kronael/arizuko/runed/api/v1"
)

const ghTextHook = "gh_text_lint.py"

// The core package mounts the hooks and the three skills the GitHub text hook names.
func TestCorePackageShipsPolicyHooks(t *testing.T) {
	cfg, folders := renderWiring(t)
	if _, _, err := container.InstallPackage(cfg.ProjectRoot, "../ant", false); err != nil {
		t.Fatal(err)
	}
	turn, err := renderTurn(cfg, folders, runedv1.RunRequest{Folder: "main", Packages: []string{"core"}}, "test", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	for _, guest := range []string{"/hooks/" + replyHook, "/hooks/" + ghTextHook, "/skills/pr-draft", "/skills/gh-comment", "/skills/gh-issue"} {
		if mount := findMount(turn.Mounts, gvisorClaudeDir+guest); mount == nil || !mount.RO {
			t.Errorf("not mounted read-only at %s%s", gvisorClaudeDir, guest)
		}
	}
}

// runGhTextHook runs the hook on one Bash call made in `dir` and returns the
// reason it denies the call with ("" when it allows).
func runGhTextHook(t *testing.T, dir, command string) string {
	t.Helper()
	event, err := json.Marshal(map[string]any{
		"hook_event_name": "PreToolUse",
		"tool_name":       "Bash",
		"tool_input":      map[string]string{"command": command},
		"cwd":             dir,
	})
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("python3", "../ant/hooks/"+ghTextHook)
	cmd.Stdin = strings.NewReader(string(event))
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("hook exited non-zero: %v", err)
	}
	if len(out) == 0 {
		return ""
	}
	var reply struct {
		Output struct {
			Event    string `json:"hookEventName"`
			Decision string `json:"permissionDecision"`
			Reason   string `json:"permissionDecisionReason"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal(out, &reply); err != nil || reply.Output.Event != "PreToolUse" || reply.Output.Decision != "deny" {
		t.Fatalf("hook output is not a PreToolUse denial: %q %v", out, err)
	}
	return reply.Output.Reason
}

func TestGhTextLint(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "bad.md"), "This PR adds retries.\n\n| Test | Result |\n|---|---|\n| unit | ok |\n\n"+
		"Generated with [Claude Code](https://claude.com/claude-code)\n")
	write(t, filepath.Join(dir, "good.md"), "\U0001F916 **TL;DR:** Retry a rate limit.\n\n"+
		"| Feature | Source | Tests | Docs |\n|---|---|---|---|\n| retry | +4 | +8 | +1 |\n")

	for _, tc := range []struct{ command, want string }{
		{"gh pr create --title t --body-file bad.md", "open with **TL;DR:**"},
		{"gh pr edit 1 --body-file bad.md", "banned attribution"},
		{`gh api -X PATCH repos/o/r/pulls/1 -f body="$(cat bad.md)"`, "must start with"},
		{"gh pr create --fill", "body not found"},
		{"gh pr create --title t --body-file missing.md", "cannot read the body file"},
		{"gh issue create --title t --body 'it broke'", "must start with"},
		{"gh pr comment 1 --body '\U0001F916 " + strings.Repeat("x", 240) + "'", "cap 240"},
		{"gh pr --repo o/r create --title t --body 'it broke'", "must start with"},
		{"gh api -X POST repos/o/r/issues -f title=t -f body='it broke'", "must start with"},
		{"x=$(true); gh pr comment 1 --body \"\U0001F916 ok $(echo 'Generated with Claude')\"", "command substitution"},
		{`REPO=$(gh repo view --json nameWithOwner); gh api -X PATCH repos/$REPO/pulls/1 -f body="$(cat bad.md)"`, "must start with"},
		{`REPO=$(gh repo view --json nameWithOwner); gh api -X PATCH repos/$REPO/pulls/1 -f body="$(cat good.md)"`, ""},
		{"gh api repos/o/r/pulls --jq '.[].number'", ""},
		{"gh pr create --title t --body-file good.md", ""},
		{"gh pr comment 1 -b'it broke'", "must start with"},
		{"gh pr comment 1 -Fbad.md", "must start with"},
		{"gh api -X POST repos/o/r/issues -ftitle=t -fbody='it broke'", "must start with"},
		{"gh pr review 1 --approve", ""},
		{`gh api graphql -f query='mutation { addPullRequestReview(input: {pullRequestId: "x", event: APPROVE}) { clientMutationId } }'`, ""},
		{`gh api graphql -f query='mutation { addPullRequestReview(input: {pullRequestId: "x", body: "it broke"}) { clientMutationId } }'`, "must start with"},
		{`gh api -X PATCH repos/o/r/pulls/1 -f body="$(cat good.md)"`, ""},
		{"gh issue create --title t --body '\U0001F916 `gh` fails with 403.'", ""},
		{"gh pr view 1 --json body", ""},
		{"echo 'This PR' >> notes.md", ""},
	} {
		got := runGhTextHook(t, dir, tc.command)
		if (tc.want == "") != (got == "") || !strings.Contains(got, tc.want) {
			t.Errorf("%s: got %q, want %q", tc.command, got, tc.want)
		}
	}
}
