// Package resident checks the two always-loaded files against the rule in
// ant/README.md: what left `ant/CLAUDE.md` and root `CLAUDE.md` lives behind a
// pointer, so a pointer that does not resolve routes the reader to nothing —
// and nothing else in the repo would notice. The agent file is seeded into
// every group and rendered into every codex and pi system prompt; a stale
// `self/<file>.md` row there is a rule the agent can no longer find.
package resident

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const root = "../.."

// gatewayCommands are the `/word` tokens routd intercepts before an agent sees
// them (`ant/skills/self/commands.md`). Every other `/word` in the agent file
// names a skill, so it must resolve under ant/skills/.
var gatewayCommands = map[string]bool{
	"new": true, "stop": true, "ping": true, "chatid": true, "root": true,
}

var (
	backtick = regexp.MustCompile("`([^`\n]+)`")
	mdLink   = regexp.MustCompile(`\]\(([^)\s]+\.md)(?:#[^)\s]*)?\)`)
	slashCmd = regexp.MustCompile(`^/([a-z][a-z0-9-]*)(?: .*)?$`)
	mdPath   = regexp.MustCompile(`^[A-Za-z0-9_.][A-Za-z0-9_./-]*\.md$`)
)

func read(t *testing.T, rel string) string {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	return string(body)
}

func exists(rel string) bool {
	_, err := os.Stat(filepath.Join(root, rel))
	return err == nil
}

// TestAgentFilePointersResolve: every `/skill` and every `<skill>/<file>.md`
// the agent file names is a real skill dir or file under ant/skills/, and
// every other `.md` it names exists in the repo. Placeholders (`<…>`) and
// home-relative paths (`~/…`) are the agent's own tree, not this repo's.
func TestAgentFilePointersResolve(t *testing.T) {
	body := read(t, "ant/CLAUDE.md")
	seen := 0
	for _, m := range backtick.FindAllStringSubmatch(body, -1) {
		tok := m[1]
		if strings.ContainsAny(tok, "<~$") {
			continue
		}
		if sm := slashCmd.FindStringSubmatch(tok); sm != nil {
			if gatewayCommands[sm[1]] {
				continue
			}
			seen++
			if !exists(filepath.Join("ant/skills", sm[1], "SKILL.md")) {
				t.Errorf("ant/CLAUDE.md names `%s` but ant/skills/%s/SKILL.md does not exist", tok, sm[1])
			}
			continue
		}
		if mdPath.MatchString(tok) {
			seen++
			if !exists(filepath.Join("ant/skills", tok)) && !exists(tok) {
				t.Errorf("ant/CLAUDE.md names `%s` but neither ant/skills/%s nor %s exists", tok, tok, tok)
			}
		}
	}
	if seen < 10 {
		t.Fatalf("matched only %d pointers in ant/CLAUDE.md; the extractor no longer sees the file's shape", seen)
	}
}

// TestAgentFileCarriesTheCarveOut: the sections ant/README.md says cannot leave
// residency — the reader must obey them before it can know to ask. A section
// dropped by a trim is invisible at runtime; here it fails the build.
func TestAgentFileCarriesTheCarveOut(t *testing.T) {
	body := read(t, "ant/CLAUDE.md")
	for _, must := range []string{
		"<messages>", "<reply-to", "<attachment", "<autocalls>", "<topic name=", "<observed>", "<link-context>",
		"blocks reach the user",
		"NEVER put a `<status>` block in `reply` or `send`",
		"verb=mention",
		"AskUserQuestion",
		"approves that action and each step it needs",
		"role:member",
		"/solve",
		"<status>",
		"403 on EVERY path",
		"NEVER fabricate",
		"GitHub shows a sent file as one long comment",
	} {
		if !strings.Contains(body, must) {
			t.Errorf("ant/CLAUDE.md no longer carries %q — a resident rule left with no pointer", must)
		}
	}
}

// TestMaintainerFilePointersResolve: root CLAUDE.md names repo files by path
// (`INSTALL.md`, resreg/README.md, `.claude/skills/eval/SKILL.md`);
// each must exist. Tokens with a placeholder (`<pkg>/README.md`) or a home
// path are skipped.
func TestMaintainerFilePointersResolve(t *testing.T) {
	body := read(t, "CLAUDE.md")
	seen := 0
	check := func(tok string) {
		if strings.ContainsAny(tok, "<~$*") || !mdPath.MatchString(tok) {
			return
		}
		seen++
		if !exists(tok) {
			t.Errorf("CLAUDE.md names `%s` but it does not exist", tok)
		}
	}
	for _, m := range backtick.FindAllStringSubmatch(body, -1) {
		check(m[1])
	}
	for _, m := range mdLink.FindAllStringSubmatch(body, -1) {
		check(m[1])
	}
	if seen < 10 {
		t.Fatalf("matched only %d pointers in CLAUDE.md; the extractor no longer sees the file's shape", seen)
	}
}

// TestMaintainerFileCarriesTheSkillReadSections: three sections of root
// CLAUDE.md are the project half of a global skill — `~/.claude/skills/refine`
// reads the live project file for its lenses, and `~/.claude/skills/release`
// reads it for the steps and the broadcast shape that override its defaults
// (ant/README.md, residency rule 4). A project skill cannot hold them: a project skill whose name
// matches a global one is shadowed by it, so the copy would reach no reader.
func TestMaintainerFileCarriesTheSkillReadSections(t *testing.T) {
	body := read(t, "CLAUDE.md")
	for _, must := range []string{
		"Refine scope",
		"Tagging a new version",
		"Announcing",
	} {
		// The heading itself, not a mention of it: root CLAUDE.md quotes
		// "## Announcing" in a cross-reference, and a skill reading the
		// section needs the section.
		if !strings.Contains(body, "\n## "+must+"\n") {
			t.Errorf("CLAUDE.md no longer carries the %q section — a skill reads it from this file", must)
		}
	}
}

// TestUnknownAddresseeHasOneRule: the manual owns when an agent answers a
// message that opens with an `@name`, and the routing reference points there.
// A second answer rule in the reference tells the agent the opposite of the
// manual, and the agent then declines a request that is for it.
func TestUnknownAddresseeHasOneRule(t *testing.T) {
	manual := read(t, "ant/CLAUDE.md")
	for _, must := range []string{
		"For another person or for the room: send nothing.",
		"An `@name` you do not know names no such person: read that message as written.",
	} {
		if !strings.Contains(manual, must) {
			t.Errorf("ant/CLAUDE.md does not carry %q", must)
		}
	}
	reference := read(t, "ant/skills/self/chat-routing.md")
	_, section, ok := strings.Cut(reference, "## `@<unknown>` prefix")
	if !ok {
		t.Fatal("ant/skills/self/chat-routing.md has no `@<unknown>` prefix section")
	}
	section, _, _ = strings.Cut(section, "\n## ")
	if !strings.Contains(section, "§ When to respond") {
		t.Error("the `@<unknown>` prefix section does not point at the manual's When to respond")
	}
	for _, second := range []string{"respond as written", "normal text"} {
		if strings.Contains(section, second) {
			t.Errorf("the `@<unknown>` prefix section states its own answer rule: %q", second)
		}
	}
}

// Month compaction must cover every day of the calendar month, including
// partial boundary weeks and trailing weeks whose week file is not written yet.
func TestCompactMemoriesMonthCoversBoundaryDays(t *testing.T) {
	body := read(t, "ant/skills/compact-memories/SKILL.md")
	if strings.Contains(body, "weeks whose Monday falls in the month") {
		t.Error("compact-memories still restricts month compaction to weeks whose Monday falls in the month")
	}
	for _, want := range []string{
		"wholly inside",
		"YYYYMMDD.md",
		"partial boundary week",
		"no week file",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("compact-memories lacks %q for month boundary coverage", want)
		}
	}
}

func TestEgressManualCoversGrantAndWildcardRefusal(t *testing.T) {
	body := read(t, "ant/skills/self/egress.md")
	for _, want := range []string{
		"/root network_allow(",
		"/root grant folder:",
		"mcp:network_allow",
		"`*`",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("ant/skills/self/egress.md lacks %q", want)
		}
	}
	manual := read(t, "ant/CLAUDE.md")
	if !strings.Contains(manual, "/root grant folder:<folder> mcp:<tool> on <folder>") {
		t.Error("ant/CLAUDE.md lacks the operator grant example")
	}
	if strings.Contains(manual, "/root … network_allow(") {
		t.Error("ant/CLAUDE.md uses a network_allow call as a grant example")
	}
}

// `codex login status` passes on a revoked login, so the oracle skill probes
// with a real call and says whom to tell.
func TestOracleSkillHasAuthProbeAndIssuesNotice(t *testing.T) {
	body := read(t, "ant/skills/oracle/SKILL.md")
	for _, want := range []string{`"reply OK"`, "401", "`#issues`", "`/login codex`"} {
		if !strings.Contains(body, want) {
			t.Errorf("ant/skills/oracle/SKILL.md lacks %q", want)
		}
	}
}

func TestFindHubAndHumanizeTriggers(t *testing.T) {
	for _, skill := range []string{"find", "hub"} {
		body := read(t, "ant/skills/"+skill+"/SKILL.md")
		for _, want := range []string{"minimality check", "risk", "condition", "five lines", "points", "table"} {
			if !strings.Contains(body, want) {
				t.Errorf("%s lacks %q in its answer rules", skill, want)
			}
		}
	}

	body := read(t, "ant/skills/humanize/SKILL.md")
	_, body, _ = strings.Cut(body, "---\n")
	header, _, _ := strings.Cut(body, "\n---")
	description, triggers, _ := strings.Cut(header, "when_to_use:")
	triggers, _, _ = strings.Cut(triggers, "\n")
	for _, want := range []string{"talk", "slides", "presentation", "speech"} {
		if !strings.Contains(description, want) || !strings.Contains(triggers, want) {
			t.Errorf("humanize lacks %q in its description or triggers", want)
		}
	}
}

func TestCodeSkillModesResolve(t *testing.T) {
	for _, path := range []string{
		"improve/redesign.md",
		"improve/architecture.md",
		"software/differential-testing.md",
	} {
		dir, file := filepath.Split(path)
		router := read(t, "ant/skills/"+dir+"SKILL.md")
		if !strings.Contains(router, "`"+file+"`") {
			t.Errorf("%sSKILL.md does not route to %s", dir, file)
		}
		if !exists("ant/skills/" + path) {
			t.Errorf("missing code skill mode %s", path)
			continue
		}
		body := read(t, "ant/skills/"+path)
		if !strings.Contains(body, "## Worked example\n") {
			t.Errorf("%s lacks a worked example", path)
		}
		if lines := strings.Count(strings.TrimSuffix(body, "\n"), "\n") + 1; lines > 40 {
			t.Errorf("%s has %d lines, limit 40", path, lines)
		}
	}
}
