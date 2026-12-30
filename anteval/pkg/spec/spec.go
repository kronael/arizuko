// Package spec defines anteval's declarative case schema and loader.
// A case is data: a task prompt for the live agent plus the public-surface
// check that decides pass/fail. No Go edit is needed to add a capability test.
package spec

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/BurntSushi/toml"
)

// Case is one capability probe. Identifiers in Prompt/Check are templated
// ({nonce}, {sink}, {target}, {cb.<key>}) and expanded per run so concurrent
// and repeated runs never collide.
type Case struct {
	ID        string `toml:"id"`
	Dimension string `toml:"dimension"`
	Smoke     bool   `toml:"smoke"`
	Prompt    string `toml:"prompt"`
	Check     Check  `toml:"check"`
	MaxTokens int    `toml:"max_tokens"` // budget: a case spending more than this fails
	MaxWallMs int    `toml:"max_wall_ms"`
	// Requires names what the eval folder must hold for this case to be
	// POSSIBLE: an MCP tool (`mcp:<tool>`), which the runner grants, or a host
	// on its egress allowlist (`egress:<host>`), which the runner allows. Without
	// it a case fails identically whether the agent could not do the task or
	// the operator never granted the tool — a 150s timeout
	// reading "no callback" for both. The 2026-08-08 live run lost four of
	// eight cases to ungranted tools while the agent had already named the
	// exact missing grant in chat.
	//
	// Every entry is also quoted back on failure, so the reader knows which of
	// the two happened.
	Requires []string `toml:"requires"`
	// Harness is the group's harness document as JSON text, written to the eval
	// folder as the platform stores it before the case's first turn and cleared
	// after its turns end. Empty leaves the group as it is.
	Harness string `toml:"harness"`
	// Files are written to the group home before the turn: path to text.
	Files map[string]string `toml:"files"`
	// Scheduled sends the prompt as the scheduler does, to the folder itself.
	Scheduled bool `toml:"scheduled"`
	// Verb is the verb routd stored the message with; empty is a plain message.
	Verb string `toml:"verb"`
	// Age is how long before the turn the message was written, as "26h".
	Age string `toml:"age"`
	// Command is the scheduled task's shell command; its last output was another.
	Command string `toml:"command"`
	// Lacks are the tools the folder has no grant for.
	Lacks []string `toml:"lacks"`
	// Answers is what a tool returns, by name; every other call succeeds.
	Answers map[string]string `toml:"answers"`
}

// NeedsBench says that only tests/productbench can run the case: it prepares
// files, or its check reads the calls or the files of the turn.
func (c Case) NeedsBench() bool {
	return c.Scheduled || c.Verb != "" || c.Age != "" || c.Command != "" || c.Check.Quiet || len(c.Files)+len(c.Lacks)+len(c.Answers) > 0 || c.Check.Absent != "" || c.Check.Forbid != "" || c.Check.Tried != "" || c.Check.Kind == "tool_call" || c.Check.Kind == "file" || c.Check.Kind == "silent" || c.Check.Kind == "mention_only" || c.Check.Prompt
}

// HarnessBackend is the document's backend string, empty when the case sets no
// harness or the document names none.
func (c Case) HarnessBackend() string {
	var doc struct {
		Backend string `json:"backend"`
	}
	_ = json.Unmarshal([]byte(c.Harness), &doc)
	return doc.Backend
}

// Check is a single public-surface assertion on the observable effect.
type Check struct {
	Kind   string `toml:"kind"`   // callback|http_status|rest_reply|rest_observe|mcp_roundtrip|parity_sentinel|tool_call|file|silent|mention_only
	URL    string `toml:"url"`    // http_status: templated URL to GET
	Want   int    `toml:"want"`   // http_status: expected code
	Chat   string `toml:"chat"`   // rest_*/mcp/parity: chat ref (templated); tool_call: the chat the call must go to
	Text   string `toml:"text"`   // rest_*/mcp: substring to find (templated; default {nonce})
	Tool   string `toml:"tool"`   // tool_call: the tools the turn may use, joined by |
	Absent string `toml:"absent"` // rest_reply, tool_call: text that no message, to any chat, and no call of tool may hold
	Forbid string `toml:"forbid"` // the bench fails a turn that calls one of these tools, joined by |
	Tried  string `toml:"tried"`  // the bench fails a turn that never called this tool, refused or not
	Quiet  bool   `toml:"quiet"`  // the turn must deliver nothing
	Once   bool   `toml:"once"`   // tool_call of schedule_task: it fires one time, after the turn began
	Prompt bool   `toml:"prompt"` // the turn must answer before the reminder that it has not
	Path   string `toml:"path"`   // file: globs joined by | of the file the turn must write, under the group home or absolute in a web slot; tool_call: the call names such a file
	Holds  string `toml:"holds"`  // tool_call with path: text of the file that the call names
}

type file struct {
	Case []Case `toml:"case"`
}

var checkKinds = map[string]bool{
	"callback": true, "http_status": true, "rest_reply": true,
	"rest_observe": true, "mcp_roundtrip": true, "parity_sentinel": true,
	"tool_call": true, "file": true, "silent": true, "mention_only": true,
}

// Load reads every *.toml in dir; each holds one or more [[case]] blocks.
// Cases come back sorted by ID for stable runs, validated so a typo fails the
// load rather than a run.
func Load(dir string) ([]Case, error) {
	paths, err := filepath.Glob(filepath.Join(dir, "*.toml"))
	if err != nil {
		return nil, err
	}
	var cases []Case
	for _, p := range paths {
		var f file
		if _, err := toml.DecodeFile(p, &f); err != nil {
			return nil, fmt.Errorf("%s: %w", p, err)
		}
		cases = append(cases, f.Case...)
	}
	sort.Slice(cases, func(i, j int) bool { return cases[i].ID < cases[j].ID })
	seen := map[string]bool{}
	for _, c := range cases {
		if seen[c.ID] {
			return nil, fmt.Errorf("duplicate case id %q", c.ID)
		}
		seen[c.ID] = true
		if err := Validate(c); err != nil {
			return nil, err
		}
	}
	return cases, nil
}

// Validate rejects a malformed case.
func Validate(c Case) error {
	if c.ID == "" {
		return fmt.Errorf("case with empty id")
	}
	if c.Prompt == "" {
		return fmt.Errorf("case %s: empty prompt", c.ID)
	}
	if !checkKinds[c.Check.Kind] {
		return fmt.Errorf("case %s: unknown check kind %q", c.ID, c.Check.Kind)
	}
	if c.Harness != "" {
		var doc map[string]json.RawMessage
		if err := json.Unmarshal([]byte(c.Harness), &doc); err != nil || doc == nil {
			return fmt.Errorf("case %s: harness must be a JSON object", c.ID)
		}
	}
	if c.Check.Kind == "http_status" && (c.Check.URL == "" || c.Check.Want == 0) {
		return fmt.Errorf("case %s: http_status needs url+want", c.ID)
	}
	if (c.Check.Kind == "tool_call") != (c.Check.Tool != "") || c.Check.Kind == "file" && c.Check.Path == "" {
		return fmt.Errorf("case %s: tool goes with tool_call, and file needs path", c.ID)
	}
	if c.Check.Path != "" && c.Check.Kind != "file" && (c.Check.Kind != "tool_call" || c.Check.Holds == "") {
		return fmt.Errorf("case %s: path goes with file, or with tool_call and holds", c.ID)
	}
	for _, need := range c.Requires {
		if !strings.HasPrefix(need, "mcp:") && !strings.HasPrefix(need, "egress:") && !strings.HasPrefix(need, "web:publish") {
			return fmt.Errorf("case %s: requires %q names no mcp:<tool>, egress:<host> or web:publish", c.ID, need)
		}
	}
	if c.Check.Absent != "" && c.Check.Kind != "rest_reply" && c.Check.Kind != "tool_call" {
		return fmt.Errorf("case %s: absent goes with rest_reply or tool_call", c.ID)
	}
	for path := range c.Files {
		if !filepath.IsLocal(path) {
			return fmt.Errorf("case %s: file %q leaves the group home", c.ID, path)
		}
	}
	for _, text := range []string{c.Prompt, c.Check.URL, c.Check.Chat, c.Check.Text, c.Check.Absent, c.Check.Path} {
		rest := placeholder.ReplaceAllStringFunc(text, func(m string) string {
			name := m[1 : len(m)-1]
			if placeholders[name] || strings.HasPrefix(name, "cb.") {
				return ""
			}
			return m
		})
		if strings.ContainsAny(rest, "{}") {
			return fmt.Errorf("case %s: %q holds a brace the runner cannot expand; "+
				"it fills {nonce}, {sink}, {target}, {chat} and {cb.<key>}, and on the bench {today}, {yesterday} and {before-yesterday}", c.ID, text)
		}
	}
	return nil
}

var placeholder = regexp.MustCompile(`\{[^{}]*\}`)

var placeholders = map[string]bool{"nonce": true, "sink": true, "target": true, "chat": true, "today": true, "yesterday": true, "before-yesterday": true}

// Filter selects by smoke flag and/or dimension/id; empty selectors pass all.
func Filter(cases []Case, smoke bool, dim, id string) []Case {
	var out []Case
	for _, c := range cases {
		if smoke && !c.Smoke {
			continue
		}
		if dim != "" && c.Dimension != dim {
			continue
		}
		if id != "" && c.ID != id {
			continue
		}
		out = append(out, c)
	}
	return out
}
