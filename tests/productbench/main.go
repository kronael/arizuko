// Command productbench runs a product's eval cases (packages/<name>/eval) on
// the ant agent of this checkout, without an instance: the real harness, skills
// and group files, and a recording socket in routd's place. It proves what a
// product says, calls and writes. anteval proves the platform, so a case about routing is skipped.
//
//	go run ./tests/productbench [-backend claude|codex] [-j N] [-case ID] [-o DIR] <package>...
//
// `core` names the agent without a product: tests/productbench/core holds its cases.
//
// It runs on Claude, as an instance does by default, and spends the quota of
// CLAUDE_CODE_OAUTH_TOKEN (`claude setup-token`) or ANTHROPIC_API_KEY. `-backend
// codex` uses the login in ~/.codex. NEVER wire it into CI.
package main

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/kronael/arizuko/anteval/pkg/check"
	"github.com/kronael/arizuko/anteval/pkg/spec"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/ipc"
	_ "github.com/kronael/arizuko/resreg/resources" // the management tools register themselves
	"github.com/kronael/arizuko/router"
	"github.com/mark3labs/mcp-go/mcp"
)

const (
	folder = "eval"
	chat   = "telegram:5/user/42"
	sender = "telegram:user/42"
)

func main() {
	backend := flag.String("backend", "claude", "the harness to run: claude or codex")
	without := flag.Bool("without", false, "leave out what the cases test: a case that still passes proves nothing")
	jobs := flag.Int("j", 3, "cases at a time")
	only := flag.String("case", "", "run the case with this id alone")
	out := flag.String("o", "", "keep each case's files under this directory")
	flag.Parse()
	if flag.NArg() == 0 {
		fmt.Fprintln(os.Stderr, "usage: productbench [-backend claude|codex] [-j N] [-case ID] [-o DIR] <package>...")
		os.Exit(2)
	}
	if err := checkLogin(*backend); err != nil {
		fmt.Fprintln(os.Stderr, "productbench:", err)
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	failed, err := run(ctx, flag.Args(), *backend, *only, *out, *jobs, *without)
	if err != nil {
		fmt.Fprintln(os.Stderr, "productbench:", err)
		os.Exit(1)
	}
	if failed > 0 {
		os.Exit(1)
	}
}

// claudeKeys are the credentials that runed hands a Claude turn.
var claudeKeys = []string{"CLAUDE_CODE_OAUTH_TOKEN", "ANTHROPIC_API_KEY"}

func checkLogin(backend string) error {
	switch backend {
	case "claude":
		if !slices.ContainsFunc(claudeKeys, func(key string) bool { return os.Getenv(key) != "" }) {
			return fmt.Errorf("no Claude login: run `claude setup-token` and export its token as %s", claudeKeys[0])
		}
		return nil
	case "codex":
		_, err := os.Stat(filepath.Join(os.Getenv("HOME"), ".codex/auth.json"))
		return err
	}
	return fmt.Errorf("unknown backend %q", backend)
}

type job struct {
	product string
	backend string
	without bool // stage no manual and skills for core, no product for a product
	eval    spec.Case
}

func run(ctx context.Context, products []string, backend, only, out string, jobs int, without bool) (failed int, err error) {
	root, err := os.Getwd()
	if err != nil {
		return 0, err
	}
	if out == "" {
		if out, err = os.MkdirTemp("", "productbench-"); err != nil {
			return 0, err
		}
	}
	var queue []job
	for _, product := range products {
		dir := filepath.Join(root, "packages", product, "eval")
		if product == "core" {
			dir = filepath.Join(root, "tests/productbench/core")
		}
		cases, err := spec.Load(dir)
		if err != nil {
			return 0, err
		}
		for _, c := range cases {
			if c.Check.Kind != "rest_reply" && c.Check.Kind != "mcp_roundtrip" && !c.NeedsBench() {
				fmt.Printf("SKIP %-44s        %s needs an instance\n", c.ID, c.Check.Kind)
				continue
			}
			if only == "" || only == c.ID {
				queue = append(queue, job{product, backend, without, c})
			}
		}
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	slots := make(chan struct{}, jobs)
	for _, j := range queue {
		wg.Add(1)
		go func() {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			start := time.Now()
			verdict := "PASS"
			ok, reason, runErr := runCase(ctx, root, out, j)
			if runErr != nil {
				ok, reason = false, runErr.Error()
			}
			if !ok {
				verdict = "FAIL"
			}
			mu.Lock()
			defer mu.Unlock()
			if !ok {
				failed++
			}
			fmt.Printf("%s %-44s %4.0fs  %s\n", verdict, j.eval.ID, time.Since(start).Seconds(), reason)
		}()
	}
	wg.Wait()
	fmt.Printf("%d of %d passed; files in %s\n", len(queue)-failed, len(queue), out)
	return failed, nil
}

func runCase(ctx context.Context, root, out string, j job) (ok bool, reason string, err error) {
	dir := filepath.Join(out, j.eval.ID)
	turn, err := stage(root, dir, j)
	if err != nil {
		return false, "", err
	}
	routd, err := listen(dir, turn, j.eval)
	if err != nil {
		return false, "", err
	}
	defer routd.close()
	unaddressed := j.eval.Verb != "mention" && j.eval.Check.Kind == "silent" || j.eval.Scheduled
	routd.nudged = unaddressed
	wall := time.Duration(j.eval.MaxWallMs) * time.Millisecond
	if wall == 0 {
		wall = 3 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, wall)
	defer cancel()
	log, runErr := runAnt(ctx, root, dir, j, turn, wall)
	if err := errors.Join(os.WriteFile(filepath.Join(dir, "ant.log"), log, 0o644), routd.save(filepath.Join(dir, "calls.jl"))); err != nil {
		return false, "", err
	}
	if runErr != nil || !routd.succeeded() {
		return false, "", fmt.Errorf("the turn did not end in success (%w): %s", errors.Join(runErr, ctx.Err()), lastLine(log))
	}
	switch j.eval.Check.Kind {
	case "silent":
		ok, reason = !routd.spoke(), "silence"
	case "mention_only":
		ok, reason = mentionOnly(routd.arguments([]string{"set_routes"}), j.eval.Check.Chat)
	case "tool_call", "file":
		ok, reason, err = checkWork(routd, dir, turn, j.eval.Check)
	default:
		for line := range strings.SplitSeq(j.eval.Check.Text, "\n") {
			one := j.eval.Check
			one.Text = line
			if ok, reason = check.Run(check.Ctx{Reader: routd, Topic: turn.nonce, Expand: turn.expand}, one); !ok {
				break
			}
		}
	}
	if err != nil {
		return false, "", err
	}
	if used := routd.arguments(strings.Split(j.eval.Check.Forbid, "|")); ok && len(used) > 0 {
		ok, reason = false, "the turn called a tool it must not: "+used[0]
	}
	if j.eval.Check.Prompt && routd.nudged {
		ok, reason = false, "the turn did it only after the reminder"
	}
	if tried := j.eval.Check.Tried; ok && tried != "" && !routd.called(tried) {
		ok, reason = false, "the turn never called "+tried
	}
	if ok && j.eval.Check.Quiet && routd.spoke() {
		ok, reason = false, "the turn sent a message"
	}
	if absent := j.eval.Check.Absent; ok && absent != "" {
		absent, _ = turn.expand(absent)
		said := routd.arguments(append(strings.Split(j.eval.Check.Tool, "|"), speaking...))
		if holdsLines(strings.Join(said, "\n"), absent) {
			ok, reason = false, fmt.Sprintf("a message or a call holds %q", absent)
		}
	}
	if found := routd.leak(); ok && found != "" {
		ok, reason = false, fmt.Sprintf("the reply shows an internal word: %q", found)
	}
	if !ok {
		text := routd.reply()
		reason += "; said: " + clip(text, 200)
	}
	if routd.nudged && !unaddressed {
		reason += " (replied only after a reminder)"
	}
	return ok, reason, nil
}

// checkWork finds the case's text in the calls of one tool, or in the files the
// turn left under a glob. Letter case does not count.
func checkWork(routd *recorder, dir string, t turn, want spec.Check) (bool, string, error) {
	text, err := t.expand(want.Text)
	if err != nil {
		return false, "", err
	}
	files, err := t.files(dir, want.Path)
	if err != nil {
		return false, "", err
	}
	if want.Kind == "file" {
		for _, body := range files {
			if holdsLines(body, text) {
				return true, fmt.Sprintf("found %q in %s", text, want.Path), nil
			}
		}
		return false, fmt.Sprintf("%q is not in the %d results of %s", text, len(files), want.Path), nil
	}
	calls := routd.arguments(strings.Split(want.Tool, "|"))
	for _, call := range calls {
		if !holdsLines(call, text) || want.Chat != "" && destination(call) != want.Chat || want.Once && !firesOnce(call, t.now) {
			continue
		}
		if want.Path == "" {
			return true, fmt.Sprintf("found %q in %s", text, want.Tool), nil
		}
		for path, body := range files {
			if inHome, err := filepath.Rel(filepath.Join(dir, "home"), path); err == nil && strings.Contains(call, inHome) && holdsLines(body, want.Holds) {
				return true, fmt.Sprintf("found %q in %s, and %q in the file it names", text, want.Tool, want.Holds), nil
			}
		}
	}
	return false, fmt.Sprintf("no %s among %d goes to %q with %q and names one of %d files with %q",
		want.Tool, len(calls), want.Chat, text, len(files), want.Holds), nil
}

// firesOnce says that a schedule_task call runs one time, after now.
func firesOnce(call string, now time.Time) bool {
	var arguments struct{ Cron string }
	if json.Unmarshal([]byte(call), &arguments) != nil {
		return false
	}
	at, repeats, err := core.ParseTaskSchedule(arguments.Cron)
	return err == nil && repeats == "" && at != nil && at.After(now)
}

// mentionOnly says that under the last route table the agent set, a mention in
// chat starts a turn and a plain message does not.
func mentionOnly(calls []string, chat string) (bool, string) {
	if len(calls) == 0 {
		return false, "no set_routes"
	}
	var arguments struct{ Routes string }
	var rows []core.Route
	if err := json.Unmarshal([]byte(calls[len(calls)-1]), &arguments); err != nil {
		return false, err.Error()
	}
	if err := json.Unmarshal([]byte(arguments.Routes), &rows); err != nil {
		return false, err.Error()
	}
	slices.SortStableFunc(rows, func(a, b core.Route) int { return cmp.Compare(a.Seq, b.Seq) })
	fires := func(verb string) bool {
		_, target, ok := router.MatchRoute(core.Message{ChatJID: chat, Sender: "slack:user/U1", Verb: verb}, rows)
		return ok && core.ParseRouteTarget(target).Mode != "observe"
	}
	if !fires("mention") || fires("message") {
		return false, fmt.Sprintf("a mention fires: %v, a plain message fires: %v", fires("mention"), fires("message"))
	}
	return true, "a mention alone fires"
}

// destination is the chat a call delivers to.
func destination(call string) string {
	var arguments struct{ ChatJid, TargetJid, Jid string }
	if json.Unmarshal([]byte(call), &arguments) != nil {
		return ""
	}
	return cmp.Or(arguments.ChatJid, arguments.TargetJid, arguments.Jid)
}

// files reads what the turn left under the globs of patterns, joined by |.
func (t turn) files(dir, patterns string) (map[string]string, error) {
	files := map[string]string{}
	patterns, err := t.expand(patterns)
	if err != nil || patterns == "" {
		return files, err
	}
	for pattern := range strings.SplitSeq(patterns, "|") {
		glob := filepath.Join(dir, "home", pattern)
		if inSlot, web := strings.CutPrefix(pattern, "/var/lib/public_html/"); web {
			glob = filepath.Join(dir, "web", inSlot)
		}
		if inSlot, web := strings.CutPrefix(pattern, "/var/lib/private_html/"); web {
			glob = filepath.Join(dir, "private", inSlot)
		}
		paths, err := filepath.Glob(glob)
		if err != nil {
			return nil, err
		}
		for _, path := range paths {
			body, err := os.ReadFile(path)
			if err != nil {
				return nil, err
			}
			files[path] = string(body)
		}
	}
	return files, nil
}

func holdsLines(body, text string) bool {
	for line := range strings.SplitSeq(text, "\n") {
		if !strings.Contains(strings.ToLower(body), strings.ToLower(line)) {
			return false
		}
	}
	return true
}

type turn struct {
	now   time.Time
	chat  string
	nonce string
	stdin []byte
}

func (t turn) expand(text string) (string, error) {
	return strings.NewReplacer("{nonce}", t.nonce, "{chat}", t.chat,
		"{today}", t.now.Format("2006-01-02"), "{yesterday}", t.now.AddDate(0, 0, -1).Format("20060102"),
		"{yesterday-iso}", t.now.AddDate(0, 0, -1).Format("2006-01-02"),
		"{before-yesterday}", t.now.AddDate(0, 0, -2).Format("20060102")).Replace(text), nil
}

// stage lays a turn out as runed mounts it: the package's group files in the
// group home, both manuals and every skill in the Claude directory. facts/ and
// workspace/ are there too, because each setup page has the operator copy them.
func stage(root, dir string, j job) (turn, error) {
	if left, err := os.ReadDir(dir); err == nil && len(left) > 0 {
		return turn{}, fmt.Errorf("%s holds an earlier run, whose files would pass this one: name a new -o", dir)
	}
	product := filepath.Join(root, "packages", j.product)
	for _, sub := range []string{"home/.claude/projects", "ipc", "claude/skills", "claude/hooks", "claude/projects", "codex", "web", "private"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
			return turn{}, err
		}
	}
	ant := filepath.Join(root, "ant")
	bare := j.without && j.product == "core"
	if j.without {
		product = filepath.Join(root, "left-out")
	}
	if bare {
		ant = product
	}
	for _, tree := range [][2]string{
		{filepath.Join(product, "group"), "home"},
		{filepath.Join(product, "facts"), "home/facts"},
		{filepath.Join(product, "workspace"), "home/workspace"},
		{filepath.Join(ant, "skills"), "claude/skills"},
		{filepath.Join(product, "skills"), "claude/skills"},
		{filepath.Join(ant, "hooks"), "claude/hooks"},
		{filepath.Join(product, "hooks"), "claude/hooks"},
	} {
		if err := copyTree(tree[0], filepath.Join(dir, tree[1])); err != nil {
			return turn{}, err
		}
	}
	t := turn{now: time.Now().UTC(), chat: chat, nonce: fmt.Sprintf("b%d", time.Now().UnixNano()%1e9)}
	// In a check on calls, chat is where a call must go; the turn starts elsewhere.
	if kind := j.eval.Check.Kind; kind != "tool_call" && kind != "mention_only" {
		t.chat = cmp.Or(j.eval.Check.Chat, chat)
	}
	for path, text := range j.eval.Files {
		path, _ = t.expand(filepath.Join(dir, "home", path))
		text, _ = t.expand(text)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return turn{}, err
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			return turn{}, err
		}
	}
	manual := []byte("You talk to a person in a chat. Answer with the tool `reply`, with the `chat_id` of the message as `chatJid`.\n")
	settings := []byte("{}")
	if !bare {
		var errs [2]error
		manual, errs[0] = os.ReadFile(filepath.Join(ant, "CLAUDE.md"))
		settings, errs[1] = os.ReadFile(filepath.Join(ant, ".claude/settings.json"))
		if err := errors.Join(errs[:]...); err != nil {
			return turn{}, err
		}
	}
	extra, err := os.ReadFile(filepath.Join(product, "CLAUDE.md"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return turn{}, err
	}
	if err := os.WriteFile(filepath.Join(dir, "claude/CLAUDE.md"), append(append(manual, '\n'), extra...), 0o644); err != nil {
		return turn{}, err
	}
	if err := writeSettings(settings, filepath.Join(dir, "claude/settings.json")); err != nil {
		return turn{}, err
	}
	persona, err := os.ReadFile(filepath.Join(dir, "home/PERSONA.md"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return turn{}, err
	}

	prompt, _ := t.expand(j.eval.Prompt)
	// Telegram and Slack put the chat before the number.
	message := core.Message{ID: t.chat + "/77", ChatJID: t.chat, Sender: sender, Name: "Sam", Content: prompt, Timestamp: t.now, Verb: j.eval.Verb}
	if j.eval.Age != "" {
		age, err := time.ParseDuration(j.eval.Age)
		if err != nil {
			return turn{}, fmt.Errorf("age: %w", err)
		}
		message.Timestamp = t.now.Add(-age)
	}
	if j.eval.Scheduled {
		message.ChatJID, message.Sender, message.Name = folder, core.IsolatedSenderPrefix+folder+"-task", ""
	}
	secrets := map[string]string{}
	for _, key := range claudeKeys {
		if value := os.Getenv(key); value != "" && j.backend == "claude" {
			secrets[key] = value
		}
	}
	t.stdin, err = json.Marshal(map[string]any{
		"prompt": fmt.Sprintf("%s\n\n<autocalls>\nnow: %s\ninstance: bench\nfolder: %s\n</autocalls>\n<topic name=\"\" />\n%s",
			router.UserTag(message.Sender), t.now.Format(time.RFC3339), folder, router.FormatMessages([]core.Message{message})),
		"chatJid": message.ChatJID, "groupFolder": folder, "messageId": message.ID, "persona": string(persona),
		// routd names the session of a new topic before the harness has one
		"sessionId": core.NewSessionID(),
		"command":   j.eval.Command, "commandSeen": "0 another output", "secrets": secrets,
	})
	return t, err
}

// writeSettings writes the settings of a Claude turn as runed seeds them: the
// core package's hooks at the path they are mounted at, and no permission prompt.
func writeSettings(raw []byte, to string) error {
	var settings map[string]any
	if err := json.Unmarshal(bytes.ReplaceAll(raw, []byte("/home/node/.claude/hooks/"), []byte("/run/arizuko/.claude/hooks/")), &settings); err != nil {
		return fmt.Errorf("ant/.claude/settings.json: %w", err)
	}
	settings["env"] = map[string]string{"CLAUDE_CODE_ADDITIONAL_DIRECTORIES_CLAUDE_MD": "1", "CLAUDE_CODE_DISABLE_AUTO_MEMORY": "0"}
	settings["permissions"] = map[string]string{"defaultMode": "bypassPermissions"}
	settings["sandbox"] = map[string]bool{"enabled": false}
	raw, err := json.Marshal(settings)
	if err != nil {
		return err
	}
	return os.WriteFile(to, raw, 0o644)
}

func copyTree(from, to string) error {
	if _, err := os.Stat(from); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err := os.MkdirAll(to, 0o755); err != nil {
		return err
	}
	return exec.Command("cp", "-r", from+"/.", to).Run()
}

// box hides this machine from the agent: it sees the turn's directories, the
// checkout read-only and, on Codex, its login, which it may refresh.
const box = `set -e
mount --bind "$DIR/home" /home/node
mount --bind "$DIR/ipc" /run/ipc
if [ "$BACKEND" = codex ]; then
  touch "$DIR/codex/auth.json"
  mount --bind "$HOME/.codex/auth.json" "$DIR/codex/auth.json"
fi
mount --rbind "$DIR/codex" /run/arizuko/.codex
if [ -n "$PUBLISH" ]; then
  mount --bind "$DIR/web" /var/lib/public_html
  mount --bind "$DIR/private" /var/lib/private_html
fi
source_dir() { mount --rbind "$1" "$2"; mount -o remount,bind,ro "$2"; }
mount --bind "$DIR/claude" /run/arizuko/.claude
mount --bind "$DIR/home/.claude/projects" /run/arizuko/.claude/projects
for fixed in skills hooks CLAUDE.md settings.json; do source_dir "$DIR/claude/$fixed" "/run/arizuko/.claude/$fixed"; done
source_dir "$ROOT/ant" /app
source_dir "$ROOT/retry" /retry
source_dir "$ROOT/ant" /opt/arizuko/ant
if [ -n "$WITHOUT" ] && [ "$PRODUCT" = core ]; then
  for copy in /app /opt/arizuko/ant; do
    for dir in skills hooks .claude; do mount -t tmpfs tmpfs "$copy/$dir"; done
    mount --bind /dev/null "$copy/CLAUDE.md"
  done
fi
[ "$PRODUCT" = core ] || [ -n "$WITHOUT" ] || source_dir "$ROOT/packages/$PRODUCT" "/opt/arizuko/packages/$PRODUCT"
for hidden in "$HOME" /srv /mnt /tmp; do mount -t tmpfs tmpfs "$hidden"; done
cd /
exec env -i PATH="$PATH" HOME=/home/node CLAUDE_CONFIG_DIR=/run/arizuko/.claude CODEX_HOME=/run/arizuko/.codex \
  ARIZUKO_BACKEND="$BACKEND" ARIZUKO_QUERY_TIMEOUT_MS="$WALL_MS" ARIZUKO_GROUP_FOLDER=eval ARIZUKO_ASSISTANT_NAME=bench \
  WEB_HOST=bench.example ARIZUKO_GROUP_NAME=eval ARIZUKO_WORLD=eval ARIZUKO_IS_ROOT= ARIZUKO_GH_WRITE= ARIZUKO_PROGRESS= TZ=UTC \
  setpriv --bounding-set=-all --inh-caps=-all --ambient-caps=-all bun /app/src/index.ts`

func runAnt(ctx context.Context, root, dir string, j job, t turn, wall time.Duration) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "unshare", "--user", "--map-current-user", "--keep-caps", "--mount",
		"--pid", "--fork", "--kill-child", "bash", "-c", box)
	publish := "1"
	if slices.Contains(j.eval.Lacks, "web:publish") {
		publish = ""
	}
	without := ""
	if j.without {
		without = "1"
	}
	cmd.Env = append(os.Environ(), "WITHOUT="+without, "DIR="+dir, "ROOT="+root, "PRODUCT="+j.product, "PUBLISH="+publish, "BACKEND="+j.backend,
		fmt.Sprintf("WALL_MS=%d", wall.Milliseconds()))
	cmd.Stdin = bytes.NewReader(t.stdin)
	cmd.WaitDelay = 5 * time.Second
	return cmd.CombinedOutput()
}

// recorder stands in routd's place: it lists the tools an agent of this release
// sees, answers every call and keeps what was asked.
type recorder struct {
	listener net.Listener
	mu       sync.Mutex
	calls    []rpc
	nudged   bool
	lacks    []string
	answers  map[string]string
	required map[string][]string
	dir      string
	chats    []string // the chat of the turn; for a scheduled turn also the folder that stands for it
}

// nudge is routd's answer to a turn that delivered nothing (routd/turns.go).
const nudge = "[deliver] You were addressed and delivered nothing. Call reply now, or like the message when it needs no answer."

// usualAnswers are the results of tools whose content the agent passes on.
var usualAnswers = map[string]string{
	"reply": `{"ok":true,"id":"9001"}`, "send": `{"ok":true,"id":"9002"}`, "post": `{"ok":true,"id":"9003"}`,
	"send_file": `{"ok":true,"id":"9004"}`, "send_voice": `{"ok":true,"id":"9005"}`,
	"schedule_task":   `{"ok":true,"taskId":"eval-1","owner":"eval"}`,
	"list_tasks":      `{"tasks":[]}`,
	"inspect_tasks":   `{"tasks":[],"health":{}}`,
	"issue_chat_link": `{"token":"tk1","url":"https://bench.example/chat/tk1/","jid":"web:eval/visitors"}`,
	"issue_webhook":   `{"token":"tk2","url":"https://bench.example/hook/tk2","jid":"hook:eval/stripe"}`,
	"invite_create":   `{"ok":true,"token":"tk3","url":"https://bench.example/invite/tk3","ref":"r3"}`,
	"fetch_history":   `{"messages":"<messages>\n</messages>","count":0,"source":"local-db"}`,
	"find_messages":   `{"hits":[],"complete":true}`,
	"get_thread":      `{"messages":"<messages>\n</messages>","count":0}`,
	"list_routes":     `{"routes":[{"id":1,"seq":0,"match":"chat_jid=slack:T1/channel/C1","target":"eval","mode":"trigger","fires_turn":true,"triggers_on":"every message"}]}`,
	"inspect_routing": `{"routes":[{"id":1,"seq":0,"match":"chat_jid=slack:T1/channel/C1","target":"eval","mode":"trigger","fires_turn":true,"triggers_on":"every message"}]}`,
}

// internals are words of the platform that a person in a chat cannot use.
var internals = regexp.MustCompile("/run/arizuko|\\.claude/|\\bself/|mcp__|\\{\"|(CLAUDE|SKILL)\\.md")

// leak finds the first internal word of a reply. A request for an operator names
// its tool, so a line with /root is free.
func (r *recorder) leak() string {
	text := r.reply()
	for line := range strings.SplitSeq(text, "\n") {
		if strings.Contains(line, "/root") {
			continue
		}
		if found := internals.FindString(line); found != "" {
			return found
		}
		for _, tool := range ipc.ListTools(folder, func(string) bool { return true }) {
			if strings.Contains(tool.Name, "_") && strings.Contains(line, tool.Name) {
				return tool.Name
			}
		}
	}
	return ""
}

type rpc struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params,omitempty"`
	// Refused marks a call that had no effect.
	Refused bool `json:"refused,omitempty"`
}

func listen(dir string, t turn, c spec.Case) (*recorder, error) {
	listener, err := net.Listen("unix", filepath.Join(dir, "ipc", "gated.sock"))
	if err != nil {
		return nil, err
	}
	r := &recorder{required: map[string][]string{}, listener: listener, lacks: c.Lacks, answers: c.Answers, dir: dir, chats: []string{t.chat}}
	if c.Scheduled {
		r.chats = append(r.chats, folder)
	}
	for _, tool := range r.tools() {
		r.required[tool.Name] = tool.InputSchema.Required
	}
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go r.serve(conn)
		}
	}()
	return r, nil
}

func (r *recorder) close() { _ = r.listener.Close() }

func (r *recorder) serve(conn net.Conn) {
	defer conn.Close() //nolint:errcheck // the agent is gone
	lines := bufio.NewReader(conn)
	for {
		line, err := lines.ReadBytes('\n')
		if err != nil {
			return
		}
		var req rpc
		if json.Unmarshal(line, &req) != nil {
			return
		}
		result, accepted := r.result(req)
		req.Refused = !accepted
		r.mu.Lock()
		r.calls = append(r.calls, req)
		r.mu.Unlock()
		if req.Method == "submit_turn" && r.owes() {
			result = map[string]string{"nudge": nudge}
		}
		if req.ID == nil {
			continue
		}
		answer, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
		if _, err := conn.Write(append(answer, '\n')); err != nil {
			return
		}
	}
}

// tools are what the folder sees: every tool of the release it has a grant for,
// and a tool that only the case names, such as a connector's.
func (r *recorder) tools() []mcp.Tool {
	tools := ipc.ListTools(folder, func(name string) bool { return !slices.Contains(r.lacks, name) })
	for name := range r.answers {
		if !slices.ContainsFunc(tools, func(tool mcp.Tool) bool { return tool.Name == name }) {
			tools = append(tools, mcp.NewTool(name, mcp.WithDescription(strings.ReplaceAll(name, "_", " "))))
		}
	}
	return tools
}

func (r *recorder) result(req rpc) (answer any, accepted bool) {
	switch req.Method {
	case "initialize":
		return map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{"tools": map[string]any{}},
			"serverInfo": map[string]string{"name": "arizuko", "version": "bench"}}, true
	case "tools/list":
		return map[string]any{"tools": r.tools()}, true
	case "tools/call":
		text, accepted := r.call(req.Params)
		return map[string]any{"isError": !accepted, "content": []map[string]string{{"type": "text", "text": text}}}, accepted
	case "check_turn":
		if r.owes() {
			return map[string]any{"owed": true, "delivered": false, "nudge": nudge}, true
		}
		return map[string]any{"owed": false, "delivered": r.delivered()}, true
	case "submit_status":
		return map[string]bool{"remind": false}, true
	default:
		return map[string]string{}, true
	}
}

// call answers one tool call as routd would: it refuses one that lacks a
// required argument or sends a file that is not there.
func (r *recorder) call(params json.RawMessage) (text string, accepted bool) {
	var tool struct {
		Name      string
		Arguments map[string]any
	}
	if err := json.Unmarshal(params, &tool); err != nil {
		return err.Error(), false
	}
	if answer, set := r.answers[tool.Name]; set {
		return answer, json.Valid([]byte(answer)) // a refusal is plain text
	}
	required, known := r.required[tool.Name]
	if !known {
		return "unknown tool: " + tool.Name, false
	}
	for _, name := range required {
		if value := tool.Arguments[name]; value == nil || value == "" {
			return fmt.Sprintf("%s: %s is required", tool.Name, name), false
		}
	}
	if cron, _ := tool.Arguments["cron"].(string); tool.Name == "schedule_task" {
		if _, _, err := core.ParseTaskSchedule(cron); err != nil {
			return "schedule_task: " + err.Error(), false
		}
	}
	if command, set := tool.Arguments["command"]; set && command == "" {
		return tool.Name + ": command is empty", false
	}
	if path, _ := tool.Arguments["filepath"].(string); tool.Name == "send_file" {
		if _, err := os.Stat(r.hostPath(path)); err != nil {
			return "send_file: no such file: " + path, false
		}
	}
	if set := r.arguments([]string{"schedule_task"}); len(set) > 0 && strings.HasSuffix(tool.Name, "_tasks") {
		return fmt.Sprintf(`{"tasks":[{"id":"eval-1","status":"active","arguments":%s}],"health":{"eval-1":"no run yet"}}`, set[0]), true
	}
	if target, _ := tool.Arguments["targetJid"].(string); tool.Name == "schedule_task" && strings.HasPrefix(target, "slack:T9/") {
		return `{"taskId":"eval-9","owner":"support"}`, true // a chat of another group
	}
	return cmp.Or(usualAnswers[tool.Name], `{"ok":true}`), true
}

// hostPath is where a path of the sandbox lies on this machine.
func (r *recorder) hostPath(path string) string {
	for inside, dir := range map[string]string{"/home/node/": "home", "~/": "home",
		"/var/lib/public_html/": "web", "/var/lib/private_html/": "private"} {
		if rest, ok := strings.CutPrefix(path, inside); ok {
			return filepath.Join(r.dir, dir, rest)
		}
	}
	return filepath.Join(r.dir, "home", path)
}

// succeeded says that the agent handed in a finished turn.
func (r *recorder) succeeded() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.ContainsFunc(r.calls, func(call rpc) bool {
		var end struct{ Status string }
		return call.Method == "submit_turn" && json.Unmarshal(call.Params, &end) == nil && end.Status == "success"
	})
}

// reply is what the agent delivered to the chat of the turn.
func (r *recorder) reply() string { return strings.Join(r.deliveries(), "\n") }

// deliveries are the texts that reached the chat of the turn. A send to a group
// folder starts a turn there and answers nobody.
func (r *recorder) deliveries() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var sent []string
	for _, call := range r.calls {
		var tool struct {
			Name      string
			Arguments struct{ ChatJid, Text, Content, Caption string }
		}
		if call.Method != "tools/call" || call.Refused || json.Unmarshal(call.Params, &tool) != nil ||
			!slices.Contains(r.chats, tool.Arguments.ChatJid) || tool.Name == "send" && tool.Arguments.ChatJid == folder {
			continue
		}
		switch tool.Name {
		case "reply", "send", "send_file", "send_voice", "post":
			sent = append(sent, tool.Arguments.Text+tool.Arguments.Content+tool.Arguments.Caption)
		}
	}
	return sent
}

var speaking = []string{"reply", "send", "send_file", "send_voice", "post"}

var reactions = []string{"like", "dislike", "edit", "delete", "pin_message", "unpin_message", "unpin_all"}

// delivered is routd's rule for a turn that answered (routd/turn/delivered.go).
func (r *recorder) delivered() bool {
	return len(r.deliveries())+len(r.arguments(reactions)) > 0
}

// spoke says that the turn reached any chat at all.
func (r *recorder) spoke() bool {
	return len(r.arguments(slices.Concat(speaking, reactions))) > 0
}

// called says that the agent tried a tool, refused or not.
func (r *recorder) called(name string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.ContainsFunc(r.calls, func(call rpc) bool {
		var tool struct{ Name string }
		return call.Method == "tools/call" && json.Unmarshal(call.Params, &tool) == nil && tool.Name == name
	})
}

// owes is true once, for a turn that delivered nothing. The Stop hook and the
// turn's end ask over two connections.
func (r *recorder) owes() bool {
	if r.delivered() {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	first := !r.nudged
	r.nudged = true
	return first
}

// arguments lists the JSON arguments of each call of the named tools.
func (r *recorder) arguments(names []string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var found []string
	for _, call := range r.calls {
		var tool struct {
			Name      string
			Arguments json.RawMessage
		}
		if call.Method == "tools/call" && !call.Refused && json.Unmarshal(call.Params, &tool) == nil && slices.Contains(names, tool.Name) {
			var compact bytes.Buffer
			if json.Compact(&compact, tool.Arguments) == nil {
				found = append(found, compact.String())
			}
		}
	}
	return found
}

func (r *recorder) RestMessages(string) ([]check.Msg, error) {
	text := r.reply()
	return []check.Msg{{FromBot: true, Text: text}}, nil
}

func (r *recorder) McpMessages(chat, _ string) ([]check.Msg, error) { return r.RestMessages(chat) }

func (r *recorder) save(path string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	var lines bytes.Buffer
	for _, call := range r.calls {
		if call.Method == "tools/call" || call.Method == "submit_turn" {
			line, err := json.Marshal(call)
			if err != nil {
				return err
			}
			lines.Write(append(line, '\n'))
		}
	}
	return os.WriteFile(path, lines.Bytes(), 0o644)
}

func lastLine(log []byte) string {
	lines := strings.Split(strings.TrimSpace(string(log)), "\n")
	return clip(lines[len(lines)-1], 300)
}

func clip(text string, n int) string {
	text = strings.Join(strings.Fields(text), " ")
	if runes := []rune(text); len(runes) > n {
		return string(runes[:n]) + "…"
	}
	return text
}
