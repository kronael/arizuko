package main

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kronael/arizuko/chanlib"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/router"
	"github.com/kronael/arizuko/store/ingress"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	raw, err := os.ReadFile("testdata/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

var fixedNow = time.Date(2026, 9, 5, 12, 0, 0, 0, time.UTC)

func mapFixture(t *testing.T, kind, name, event, file string) chanlib.InboundMsg {
	t.Helper()
	msg, drop, err := mapEvent(kind, name, event, "d-"+file, fixture(t, file), fixedNow, "")
	if err != nil || drop != "" {
		t.Fatalf("%s: err=%v drop=%q", file, err, drop)
	}
	return msg
}

func TestMapEvent_Fixtures(t *testing.T) {
	cases := []struct {
		file, event                 string
		jid, verb, topic, id        string
		sender, replyTo, contentHas string
		ts                          int64
	}{
		{"ping", "ping", "github:kronael/arizuko", "ping", "", "gh-dd-ping",
			"github:kronael", "", "ping: Keep it logically awesome.", fixedNow.Unix()},
		{"push", "push", "github:kronael/arizuko", "merge", "", "gh-dd-push",
			"github:kronael", "", "kronael pushed 2 commit(s) to refs/heads/main\n- b7c8d9e fix(routd): drop the stale topic cursor\n- 0f1e2d3 docs(changelog): v0.63.1",
			time.Date(2026, 9, 5, 9, 14, 44, 0, time.UTC).Unix()},
		{"issues_opened", "issues", "github:kronael/arizuko/issue/3", "message", "", "gh-dd-issues_opened",
			"github:kronael", "", "opened issue #3: gitd: GitHub events as messages\n\nA repo's events", fixedNow.Unix()},
		{"pull_request_opened", "pull_request", "github:kronael/arizuko/pr/12", "message", "", "gh-dd-pull_request_opened",
			"github:rhias", "", "opened PR #12: feat(gitd): GitHub as an ingress channel (gitd → main)\n\nWebhooks land",
			time.Date(2026, 9, 5, 10, 0, 0, 0, time.UTC).Unix()},
		{"pull_request_merged", "pull_request", "github:kronael/arizuko/pr/12", "pull_request", "", "gh-dd-pull_request_merged",
			"github:kronael", "", "kronael merged PR #12: feat(gitd): GitHub as an ingress channel",
			time.Date(2026, 9, 5, 11, 0, 0, 0, time.UTC).Unix()},
		{"issue_comment_created", "issue_comment", "github:kronael/arizuko/pr/12", "message", "", "gh-c4567890123",
			"github:kronael", "", "@arizuko can you review the signature check in verify.go?",
			time.Date(2026, 9, 5, 10, 5, 30, 0, time.UTC).Unix()},
		{"issue_comment_created_crackbox", "issue_comment", "github:kronael/crackbox/issue/7", "message", "", "gh-c4567890999",
			"github:rhias", "", "Reproduced on 6.1; the proxy PID file is stale.",
			time.Date(2026, 9, 5, 10, 6, 0, 0, time.UTC).Unix()},
		{"pull_request_review_comment_created", "pull_request_review_comment", "github:kronael/arizuko/pr/12", "message", "", "gh-rc5678901234",
			"github:kronael", "gh-rc5678901200", "Constant-time compare — good. Also reject an empty secret.",
			time.Date(2026, 9, 5, 10, 7, 15, 0, time.UTC).Unix()},
	}
	for _, c := range cases {
		msg := mapFixture(t, ingress.GitHubSourceApp, "arizuko-krons", c.event, c.file)
		if msg.ChatJID != c.jid || msg.Verb != c.verb || msg.Topic != c.topic || msg.ID != c.id ||
			msg.Sender != c.sender || msg.ReplyTo != c.replyTo || msg.Timestamp != c.ts {
			t.Errorf("%s: got jid=%q verb=%q topic=%q id=%q sender=%q reply_to=%q ts=%d\n want jid=%q verb=%q topic=%q id=%q sender=%q reply_to=%q ts=%d",
				c.file, msg.ChatJID, msg.Verb, msg.Topic, msg.ID, msg.Sender, msg.ReplyTo, msg.Timestamp,
				c.jid, c.verb, c.topic, c.id, c.sender, c.replyTo, c.ts)
		}
		if !strings.Contains(msg.Content, c.contentHas) {
			t.Errorf("%s: content = %q, want it to hold %q", c.file, msg.Content, c.contentHas)
		}
		if !msg.IsGroup || msg.SenderName != strings.TrimPrefix(c.sender, "github:") {
			t.Errorf("%s: is_group=%v sender_name=%q", c.file, msg.IsGroup, msg.SenderName)
		}
		if _, ok := chanlib.ParseGitHubJID(msg.ChatJID); !ok {
			t.Errorf("%s: %q does not parse as a GitHub JID", c.file, msg.ChatJID)
		}
	}
}

// One App secret, two repos: two JIDs, two topics, and the route table tells
// them apart without any per-repo registration (gitd/README.md).
func TestMapEvent_TwoReposOneSecret(t *testing.T) {
	a := mapFixture(t, ingress.GitHubSourceApp, "arizuko-krons", "issue_comment", "issue_comment_created")
	b := mapFixture(t, ingress.GitHubSourceApp, "arizuko-krons", "issue_comment", "issue_comment_created_crackbox")
	if a.ChatJID == b.ChatJID || a.ChatJID != "github:kronael/arizuko/pr/12" || b.ChatJID != "github:kronael/crackbox/issue/7" {
		t.Fatalf("jids: %q vs %q", a.ChatJID, b.ChatJID)
	}
	a.Verb, b.Verb = "mention", "mention"
	routes, err := ingress.GitHubSourceRoutes("app/arizuko-krons", "eng")
	if err != nil {
		t.Fatal(err)
	}
	if got := resolve(routes, a); got.Folder != "eng" || got.Mode != "" {
		t.Errorf("arizuko comment resolved to %+v", got)
	}
	if got := resolve(routes, b); got.Folder != "eng" || got.Mode != "" {
		t.Errorf("crackbox comment resolved to %+v", got)
	}
	narrower, err := ingress.GitHubSourceRoutes("repo/kronael/crackbox", "ops")
	if err != nil {
		t.Fatal(err)
	}
	routes = append(routes, narrower...)
	if got := resolve(routes, b); got.Folder != "ops" || got.Mode != "" {
		t.Errorf("crackbox comment with a repo registration resolved to %+v, want ops", got)
	}
	if got := resolve(routes, a); got.Folder != "eng" {
		t.Errorf("arizuko comment after crackbox registration resolved to %+v, want eng", got)
	}
}

func TestMapEvent_PRCommentRequiresMentionDespiteAssignees(t *testing.T) {
	raw := fixture(t, "issue_comment_created_assigned")
	cases := []struct {
		name, login, verb string
	}{
		{"bot assigned", botLogin, "message"},
		{"another login", "alice", "message"},
		{"login unresolved", "", "message"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			msg, drop, err := mapEvent(ingress.GitHubSourceRepo, "kronael/arizuko", "issue_comment", "d", raw, fixedNow, c.login)
			if err != nil || drop != "" {
				t.Fatalf("err=%v drop=%q", err, drop)
			}
			if msg.ChatJID != "github:kronael/arizuko/pr/12" {
				t.Errorf("chat_jid = %q, want the pull request", msg.ChatJID)
			}
			if msg.Verb != c.verb {
				t.Errorf("verb = %q, want %q", msg.Verb, c.verb)
			}
		})
	}
}

// Observe vs trigger is the route's decision: the same registration observes
// a push and triggers on a comment (gitd/README.md).
func TestMapEvent_ObserveVersusTrigger(t *testing.T) {
	routes, err := ingress.GitHubSourceRoutes("repo/kronael/arizuko", "eng")
	if err != nil {
		t.Fatal(err)
	}
	push := mapFixture(t, ingress.GitHubSourceRepo, "kronael/arizuko", "push", "push")
	if got := resolve(routes, push); got.Folder != "eng" || got.Mode != "observe" {
		t.Errorf("push resolved to %+v, want eng?observe", got)
	}
	merged := mapFixture(t, ingress.GitHubSourceRepo, "kronael/arizuko", "pull_request", "pull_request_merged")
	if got := resolve(routes, merged); got.Folder != "eng" || got.Mode != "observe" {
		t.Errorf("merge resolved to %+v, want eng?observe", got)
	}
	opened := mapFixture(t, ingress.GitHubSourceRepo, "kronael/arizuko", "pull_request", "pull_request_opened")
	if got := resolve(routes, opened); got.Folder != "eng" || got.Mode != "observe" {
		t.Errorf("unassigned PR opened resolved to %+v, want eng?observe", got)
	}
	comment := mapFixture(t, ingress.GitHubSourceRepo, "kronael/arizuko", "issue_comment", "issue_comment_created")
	if got := resolve(routes, comment); got.Folder != "eng" || got.Mode != "observe" {
		t.Errorf("comment on an unassigned PR resolved to %+v, want eng?observe", got)
	}
	assignedComment, drop, err := mapEvent(ingress.GitHubSourceRepo, "kronael/arizuko", "issue_comment", "d",
		fixture(t, "issue_comment_created_assigned"), fixedNow, botLogin)
	if err != nil || drop != "" {
		t.Fatalf("err=%v drop=%q", err, drop)
	}
	if got := resolve(routes, assignedComment); got.Folder != "eng" || got.Mode != "observe" {
		t.Errorf("comment on a PR assigned to the bot resolved to %+v, want eng observe", got)
	}
	assignedOpened, _, err := mapEvent(ingress.GitHubSourceRepo, "kronael/arizuko", "pull_request", "d",
		body(`"action":"opened",`+assigned("hello", botLogin)), fixedNow, botLogin)
	if err != nil {
		t.Fatal(err)
	}
	if got := resolve(routes, assignedOpened); got.Folder != "eng" || got.Mode != "observe" {
		t.Errorf("PR opened assigned to the bot resolved to %+v, want eng?observe", got)
	}
	named, _, err := mapEvent(ingress.GitHubSourceRepo, "kronael/arizuko", "issue_comment", "d",
		body(`"action":"created","issue":{"number":9,"title":"t","pull_request":{}},"comment":{"id":1,"body":"@arizuko-bot look"}`), fixedNow, botLogin)
	if err != nil {
		t.Fatal(err)
	}
	if got := resolve(routes, named); got.Folder != "eng" || got.Mode != "" {
		t.Errorf("comment naming the bot resolved to %+v, want eng trigger", got)
	}
	ping := mapFixture(t, ingress.GitHubSourceRepo, "kronael/arizuko", "ping", "ping")
	if got := resolve(routes, ping); got.Folder != "eng" || got.Mode != "observe" {
		t.Errorf("ping resolved to %+v, want eng?observe", got)
	}
}

func resolve(routes []core.Route, msg chanlib.InboundMsg) core.RouteTarget {
	sorted := slices.Clone(routes)
	slices.SortStableFunc(sorted, func(a, b core.Route) int { return a.Seq - b.Seq })
	return router.ResolveRouteTarget(core.Message{ChatJID: msg.ChatJID, Sender: msg.Sender, Verb: msg.Verb}, sorted)
}

func TestMapEvent_SourceContainment(t *testing.T) {
	arizuko := fixture(t, "issue_comment_created")
	if _, _, err := mapEvent(ingress.GitHubSourceRepo, "kronael/arizuko", "issue_comment", "d", arizuko, fixedNow, ""); err != nil {
		t.Errorf("own repo rejected: %v", err)
	}
	if _, _, err := mapEvent(ingress.GitHubSourceRepo, "Kronael/Arizuko", "issue_comment", "d", arizuko, fixedNow, ""); err != nil {
		t.Errorf("case-insensitive repo rejected: %v", err)
	}
	if _, _, err := mapEvent(ingress.GitHubSourceRepo, "kronael/crackbox", "issue_comment", "d", arizuko, fixedNow, ""); !errors.Is(err, errSourceMismatch) {
		t.Errorf("other repo err = %v, want mismatch", err)
	}
	if _, _, err := mapEvent(ingress.GitHubSourceOrg, "kronael", "issue_comment", "d", arizuko, fixedNow, ""); err != nil {
		t.Errorf("own org rejected: %v", err)
	}
	if _, _, err := mapEvent(ingress.GitHubSourceOrg, "rhias", "issue_comment", "d", arizuko, fixedNow, ""); !errors.Is(err, errSourceMismatch) {
		t.Errorf("other org err = %v, want mismatch", err)
	}
	if _, _, err := mapEvent(ingress.GitHubSourceApp, "x", "ping", "d", fixture(t, "ping"), fixedNow, ""); err != nil {
		t.Errorf("app ping (sent before any installation) rejected: %v", err)
	}
	noInstall := []byte(`{"action":"opened","sender":{"login":"a","type":"User"},"issue":{"number":1,"title":"t"},
		"repository":{"name":"r","full_name":"a/r","owner":{"login":"a"}}}`)
	if _, _, err := mapEvent(ingress.GitHubSourceApp, "x", "issues", "d", noInstall, fixedNow, ""); err == nil {
		t.Error("app source accepted a delivery without an installation")
	}
	if _, _, err := mapEvent(ingress.GitHubSourceApp, "x", "issue_comment", "d", []byte(`{"sender":`), fixedNow, ""); err == nil {
		t.Error("invalid json accepted")
	}
	if _, _, err := mapEvent(ingress.GitHubSourceApp, "x", "issues", "d", []byte(`{"action":"opened","sender":{"login":"a"},"installation":{"id":1}}`), fixedNow, ""); err == nil {
		t.Error("issues event without issue accepted")
	}
}

func TestMapEvent_AppInstallationID(t *testing.T) {
	for _, id := range []string{"0", "-1"} {
		body := []byte(`{"installation":{"id":` + id + `},"sender":{"login":"a","type":"User"}}`)
		if _, _, err := mapEvent(ingress.GitHubSourceApp, "x", "release", "d", body, fixedNow, ""); err == nil {
			t.Errorf("installation id %s accepted", id)
		}
	}
}

// A push to the default branch is `merge`, so a route can watch merges to
// master; routes cannot match the ref itself.
func TestMapEvent_DefaultBranchPushIsMerge(t *testing.T) {
	cases := []struct {
		name, ref, repoExtra, verb string
	}{
		{"default branch", "refs/heads/master", `,"default_branch":"master"`, "merge"},
		{"feature branch", "refs/heads/feat", `,"default_branch":"master"`, "push"},
		{"no default_branch", "refs/heads/master", "", "push"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			body := []byte(`{"ref":"` + c.ref + `","commits":[{"id":"abc","message":"fix"}],
				"sender":{"login":"rhias","type":"User"},"installation":{"id":1},
				"repository":{"name":"arizuko","full_name":"kronael/arizuko","owner":{"login":"kronael"}` +
				c.repoExtra + `}}`)
			msg, drop, err := mapEvent(ingress.GitHubSourceApp, "x", "push", "d", body, fixedNow, botLogin)
			if err != nil || drop != "" {
				t.Fatalf("err=%v drop=%q", err, drop)
			}
			if msg.Verb != c.verb {
				t.Errorf("verb = %q, want %q", msg.Verb, c.verb)
			}
			if !strings.Contains(msg.Content, "rhias pushed 1 commit(s) to "+c.ref) {
				t.Errorf("content = %q", msg.Content)
			}
		})
	}
}

// Default-branch pushes by the bot or a GitHub App account still deliver as
// verb=merge; non-default branch pushes by self or a bot stay dropped.
func TestMapEvent_DefaultBranchPushBySelfOrBot(t *testing.T) {
	cases := []struct {
		name, ref, senderLogin, senderType, commitMsg, wantDrop, wantVerb string
	}{
		{"self default branch with mention", "refs/heads/main", botLogin, "User", "merge PR, cc @" + botLogin, "", "merge"},
		{"bot default branch", "refs/heads/main", "github-actions[bot]", "Bot", "release bump", "", "merge"},
		{"self feature branch", "refs/heads/feature", botLogin, "User", "wip", "self", ""},
		{"bot feature branch", "refs/heads/feature", "github-actions[bot]", "Bot", "wip", "bot", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			raw := []byte(fmt.Sprintf(`{"ref":%q,"commits":[{"id":"abc1234","message":%q}],
				"sender":{"login":%q,"type":%q},"installation":{"id":1},
				"repository":{"name":"arizuko","full_name":"kronael/arizuko","owner":{"login":"kronael"},"default_branch":"main"}}`,
				c.ref, c.commitMsg, c.senderLogin, c.senderType))
			msg, drop, err := mapEvent(ingress.GitHubSourceApp, "x", "push", "d", raw, fixedNow, botLogin)
			if err != nil {
				t.Fatalf("unexpected err=%v", err)
			}
			if drop != c.wantDrop {
				t.Fatalf("drop=%q, want %q", drop, c.wantDrop)
			}
			if c.wantDrop == "" && msg.Verb != c.wantVerb {
				t.Errorf("verb=%q, want %q", msg.Verb, c.wantVerb)
			}
		})
	}
}

func TestMapEvent_DropsBots(t *testing.T) {
	if _, drop, err := mapEvent(ingress.GitHubSourceApp, "x", "issue_comment", "d", fixture(t, "issue_comment_bot"), fixedNow, ""); err != nil || drop != "bot" {
		t.Fatalf("drop=%q err=%v", drop, err)
	}
}

// workflow_job and non-completed CI lifecycle deliveries are dropped before
// storage so they do not flood routd.messages.
func TestMapEvent_DropsWorkflowJobAndIncompleteCI(t *testing.T) {
	cases := []struct {
		name, event, payload, wantDrop string
	}{
		{"workflow_job queued by human", "workflow_job",
			`"action":"queued","workflow_job":{"name":"build","status":"queued"}`, "unsubscribed"},
		{"workflow_job completed by human", "workflow_job",
			`"action":"completed","workflow_job":{"name":"build","status":"completed","conclusion":"success"}`, "unsubscribed"},
		{"check_run created", "check_run",
			`"action":"created","check_run":{"name":"ci","status":"queued","output":{"summary":"@arizuko-bot look"}}`, "ci_incomplete"},
		{"check_suite requested", "check_suite",
			`"action":"requested","check_suite":{"status":"queued"}`, "ci_incomplete"},
		{"workflow_run in_progress", "workflow_run",
			`"action":"in_progress","workflow_run":{"name":"ci","status":"in_progress"}`, "ci_incomplete"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, drop, err := mapEvent(ingress.GitHubSourceApp, "x", c.event, "d", body(c.payload), fixedNow, botLogin)
			if err != nil {
				t.Fatalf("unexpected err=%v", err)
			}
			if drop != c.wantDrop {
				t.Errorf("drop=%q, want %q", drop, c.wantDrop)
			}
		})
	}
}

func TestMapEvent_UnknownEventLandsOnRepo(t *testing.T) {
	body := []byte(`{"action":"created","sender":{"login":"kronael","type":"User"},"installation":{"id":1},
		"repository":{"name":"arizuko","full_name":"kronael/arizuko","owner":{"login":"kronael"}}}`)
	msg, _, err := mapEvent(ingress.GitHubSourceApp, "x", "release", "d1", body, fixedNow, "")
	if err != nil || msg.ChatJID != "github:kronael/arizuko" || msg.Verb != "release" || msg.Content != "[github kind=release id=gh-dd1]\n\nkronael release created" || msg.ID != "gh-dd1" {
		t.Fatalf("release: %+v err=%v", msg, err)
	}
	orgOnly := []byte(`{"action":"member_added","sender":{"login":"kronael","type":"User"},"installation":{"id":1},"organization":{"login":"kronael-org"}}`)
	msg, _, err = mapEvent(ingress.GitHubSourceApp, "x", "organization", "d2", orgOnly, fixedNow, "")
	if err != nil || msg.ChatJID != "github:kronael-org" || msg.Topic != "" {
		t.Fatalf("organization: %+v err=%v", msg, err)
	}
	if _, _, err := mapEvent(ingress.GitHubSourceApp, "x", "organization", "", orgOnly, fixedNow, ""); err != nil {
		t.Fatalf("missing delivery id: %v", err)
	}
}

// TestMapEvent_AppAcceptsRepoWhenFlagged pins the GITHUB_APP_ACCEPTS_REPO
// bypass: an App-kind source takes a plain repository delivery, which carries
// no installation, and the JID still names the repository. BUGS L409.
func TestMapEvent_AppAcceptsRepoWhenFlagged(t *testing.T) {
	noInstall := []byte(`{"action":"created","sender":{"login":"a","type":"User"},
		"issue":{"number":7,"title":"t"},"comment":{"body":"hello"},
		"repository":{"name":"r","full_name":"a/r","owner":{"login":"a"}}}`)

	if _, _, err := mapEvent(ingress.GitHubSourceApp, "x", "issue_comment", "d", noInstall, fixedNow, ""); err == nil {
		t.Fatal("app source accepted a delivery without an installation while the flag is off")
	}

	appAcceptsRepo = true
	t.Cleanup(func() { appAcceptsRepo = false })

	msg, drop, err := mapEvent(ingress.GitHubSourceApp, "x", "issue_comment", "d", noInstall, fixedNow, "")
	if err != nil || drop != "" {
		t.Fatalf("flagged delivery refused: drop=%q err=%v", drop, err)
	}
	if want := "github:a/r/issue/7"; msg.ChatJID != want {
		t.Errorf("ChatJID = %q, want %q", msg.ChatJID, want)
	}
}

const botLogin = "arizuko-bot"

// body builds a webhook payload around one event's own fields.
func body(extra string) []byte {
	return []byte(`{` + extra + `,"sender":{"login":"rhias","type":"User"},"installation":{"id":1},
		"repository":{"name":"arizuko","full_name":"kronael/arizuko","owner":{"login":"kronael"}}}`)
}

const prFields = `"pull_request":{"number":5,"title":"t","body":"%s","head":{"ref":"a"},"base":{"ref":"main"}}`

// prAssigned is prFields with the assignee set GitHub sends on every
// pull_request-carrying event.
const prAssigned = `"pull_request":{"number":5,"title":"t","body":"%s","head":{"ref":"a"},"base":{"ref":"main"},"assignees":[{"login":"%s","type":"User"}]}`

func assigned(prBody, login string) string {
	return fmt.Sprintf(prAssigned, prBody, login)
}

// issueAssigned is the issue object of an issue_comment or issues delivery
// with an assignee set. GitHub keeps a pull request's assignees here too.
func issueAssigned(login string) string {
	return `"issue":{"number":9,"title":"t","assignees":[{"login":"` + login + `","type":"User"}]}`
}

// What an event IS decides its verb: being asked wakes the agent (mention),
// ambient repository traffic does not (the GitHub event name).
func TestMapEvent_VerbIsWhatTheEventIs(t *testing.T) {
	pr := func(body string) string { return strings.Replace(prFields, "%s", body, 1) }
	cases := []struct {
		name, event, payload, verb string
	}{
		{"review requested from the bot", "pull_request",
			`"action":"review_requested","requested_reviewer":{"login":"arizuko-bot"},` + pr(""), "mention"},
		{"review requested from the bot, other case", "pull_request",
			`"action":"review_requested","requested_reviewer":{"login":"Arizuko-Bot"},` + pr(""), "mention"},
		{"review requested from someone else", "pull_request",
			`"action":"review_requested","requested_reviewer":{"login":"alice"},` + pr(""), "pull_request"},
		{"review requested from a login holding the bot's name", "pull_request",
			`"action":"review_requested","requested_reviewer":{"login":"arizuko-bot2"},` + pr(""), "pull_request"},
		{"review requested from a team", "pull_request",
			`"action":"review_requested","requested_team":{"name":"arizuko-bot"},` + pr(""), "pull_request"},
		{"review request removed from the bot", "pull_request",
			`"action":"review_request_removed","requested_reviewer":{"login":"arizuko-bot"},` + pr(""), "pull_request"},
		{"PR assigned to the bot", "pull_request",
			`"action":"assigned","assignee":{"login":"arizuko-bot"},` + pr(""), "mention"},
		{"PR assigned to someone else", "pull_request",
			`"action":"assigned","assignee":{"login":"alice"},` + pr(""), "pull_request"},
		{"issue assigned to the bot", "issues",
			`"action":"assigned","assignee":{"login":"arizuko-bot"},"issue":{"number":9,"title":"t"}`, "mention"},
		{"issue assigned to someone else", "issues",
			`"action":"assigned","assignee":{"login":"alice"},"issue":{"number":9,"title":"t"}`, "issues"},
		{"PR unassigned from the bot", "pull_request",
			`"action":"unassigned","assignee":{"login":"arizuko-bot"},` + pr(""), "pull_request"},
		{"PR synchronized", "pull_request", `"action":"synchronize",` + pr(""), "pull_request"},
		{"PR labeled", "pull_request", `"action":"labeled",` + pr(""), "pull_request"},
		{"PR closed unmerged", "pull_request", `"action":"closed",` + pr(""), "pull_request"},
		{"PR opened", "pull_request", `"action":"opened",` + pr("hello"), "message"},
		{"PR opened naming the bot", "pull_request", `"action":"opened",` + pr("cc @arizuko-bot please look"), "mention"},
		{"PR opened naming a longer login", "pull_request", `"action":"opened",` + pr("cc @arizuko-bot2 please look"), "message"},
		{"issue opened naming the bot", "issues",
			`"action":"opened","issue":{"number":9,"title":"t","body":"@arizuko-bot ?"}`, "mention"},
		{"issue edited naming the bot", "issues",
			`"action":"edited","issue":{"number":9,"title":"t","body":"@arizuko-bot ?"}`, "mention"},
		{"issue comment naming the bot", "issue_comment",
			`"action":"created","issue":{"number":9,"title":"t"},"comment":{"id":1,"body":"@arizuko-bot ?"}`, "mention"},
		{"issue comment deleted naming the bot", "issue_comment",
			`"action":"deleted","issue":{"number":9,"title":"t"},"comment":{"id":1,"body":"@arizuko-bot ?"}`, "issue_comment"},
		{"discussion naming the bot", "discussion",
			`"action":"created","discussion":{"title":"t","body":"@arizuko-bot ?"}`, "mention"},
		{"discussion without the bot", "discussion",
			`"action":"created","discussion":{"title":"t","body":"hello"}`, "discussion"},
		{"discussion comment naming the bot", "discussion_comment",
			`"action":"created","discussion":{"title":"t"},"comment":{"id":1,"body":"@arizuko-bot ?"}`, "mention"},
		{"commit comment naming the bot", "commit_comment",
			`"action":"created","comment":{"id":1,"body":"@arizuko-bot ?"}`, "mention"},
		{"project status update naming the bot", "projects_v2_status_update",
			`"action":"created","projects_v2_status_update":{"body":"@arizuko-bot ?"}`, "mention"},
		{"push whose commit names the bot", "push",
			`"ref":"refs/heads/x","commits":[{"id":"abc","message":"fix, cc @arizuko-bot"}]`, "mention"},
		{"push without the bot", "push",
			`"ref":"refs/heads/x","commits":[{"id":"abc","message":"fix"}]`, "push"},
		{"check run output naming the bot", "check_run",
			`"action":"completed","check_run":{"name":"ci","status":"completed","conclusion":"failure","output":{"summary":"@arizuko-bot look"}}`, "mention"},
		{"workflow run naming the bot", "workflow_run",
			`"action":"completed","workflow_run":{"name":"ci","status":"completed","conclusion":"failure","display_title":"@arizuko-bot look"}`, "mention"},
		{"check run without the bot", "check_run",
			`"action":"completed","check_run":{"name":"ci","status":"completed","conclusion":"failure","output":{"summary":"3 failed"}}`, "check_run"},
		{"issue labeled naming the bot", "issues",
			`"action":"labeled","issue":{"number":9,"title":"t","body":"@arizuko-bot ?"}`, "issues"},
		{"comment", "issue_comment",
			`"action":"created","issue":{"number":9,"title":"t"},"comment":{"id":1,"body":"hello"}`, "message"},
		{"comment naming the bot", "issue_comment",
			`"action":"created","issue":{"number":9,"title":"t","pull_request":{}},"comment":{"id":1,"body":"hey @arizuko-bot, look"}`, "mention"},
		{"comment naming the bot in other case", "issue_comment",
			`"action":"created","issue":{"number":9,"title":"t","pull_request":{}},"comment":{"id":1,"body":"@ARIZUKO-BOT look"}`, "mention"},
		{"comment ending on the bot's name", "issue_comment",
			`"action":"created","issue":{"number":9,"title":"t","pull_request":{}},"comment":{"id":1,"body":"ping @arizuko-bot"}`, "mention"},
		{"comment naming a longer login", "issue_comment",
			`"action":"created","issue":{"number":9,"title":"t","pull_request":{}},"comment":{"id":1,"body":"hey @arizuko-bot2 look"}`, "message"},
		{"comment naming a longer login with a suffix", "issue_comment",
			`"action":"created","issue":{"number":9,"title":"t","pull_request":{}},"comment":{"id":1,"body":"hey @arizuko-botany look"}`, "message"},
		{"comment naming a hyphenated longer login", "issue_comment",
			`"action":"created","issue":{"number":9,"title":"t","pull_request":{}},"comment":{"id":1,"body":"hey @arizuko-bot-helper look"}`, "message"},
		{"comment naming a login the bot's name ends", "issue_comment",
			`"action":"created","issue":{"number":9,"title":"t","pull_request":{}},"comment":{"id":1,"body":"hey @not-arizuko-bot look"}`, "message"},
		{"comment with an address", "issue_comment",
			`"action":"created","issue":{"number":9,"title":"t","pull_request":{}},"comment":{"id":1,"body":"mail me@arizuko-bot.dev"}`, "message"},
		{"comment without the @", "issue_comment",
			`"action":"created","issue":{"number":9,"title":"t","pull_request":{}},"comment":{"id":1,"body":"arizuko-bot look"}`, "message"},
		{"edited comment naming the bot", "issue_comment",
			`"action":"edited","issue":{"number":9,"title":"t","pull_request":{}},"comment":{"id":1,"body":"@arizuko-bot"}`, "mention"},
		{"review comment naming the bot", "pull_request_review_comment",
			`"action":"created",` + pr("") + `,"comment":{"id":2,"path":"a.go","body":"@arizuko-bot why?"}`, "mention"},
		{"review comment", "pull_request_review_comment",
			`"action":"created",` + pr("") + `,"comment":{"id":2,"path":"a.go","body":"why?"}`, "message"},
		{"review naming the bot", "pull_request_review",
			`"action":"submitted",` + pr("") + `,"review":{"id":3,"state":"commented","body":"@arizuko-bot fix"}`, "mention"},
		{"review with text", "pull_request_review",
			`"action":"submitted",` + pr("") + `,"review":{"id":3,"state":"commented","body":"fix"}`, "message"},
		{"comment on an issue assigned to the bot", "issue_comment",
			`"action":"created",` + issueAssigned("arizuko-bot") + `,"comment":{"id":1,"body":"hello"}`, "message"},
		{"comment on an issue assigned to someone else", "issue_comment",
			`"action":"created",` + issueAssigned("alice") + `,"comment":{"id":1,"body":"hello"}`, "message"},
		{"comment on an unassigned issue", "issue_comment",
			`"action":"created","issue":{"number":9,"title":"t","assignees":[]},"comment":{"id":1,"body":"hello"}`, "message"},
		{"comment on an issue assigned to the bot in other case", "issue_comment",
			`"action":"created",` + issueAssigned("Arizuko-Bot") + `,"comment":{"id":1,"body":"hello"}`, "message"},
		{"comment on an issue assigned to a longer login", "issue_comment",
			`"action":"created",` + issueAssigned("arizuko-bot2") + `,"comment":{"id":1,"body":"hello"}`, "message"},
		{"edited comment on an issue assigned to the bot", "issue_comment",
			`"action":"edited",` + issueAssigned("arizuko-bot") + `,"comment":{"id":1,"body":"hello"}`, "issue_comment"},
		{"issue opened already assigned to the bot", "issues",
			`"action":"opened",` + issueAssigned("arizuko-bot") + `,"assignee":{"login":"arizuko-bot"}`, "message"},
		{"issue labeled while assigned to the bot", "issues",
			`"action":"labeled",` + issueAssigned("arizuko-bot"), "issues"},
		{"review comment on a PR assigned to the bot", "pull_request_review_comment",
			`"action":"created",` + assigned("", "arizuko-bot") + `,"comment":{"id":2,"path":"a.go","body":"why?"}`, "message"},
		{"review comment on a PR assigned to someone else", "pull_request_review_comment",
			`"action":"created",` + assigned("", "alice") + `,"comment":{"id":2,"path":"a.go","body":"why?"}`, "message"},
		{"review with text on a PR assigned to the bot", "pull_request_review",
			`"action":"submitted",` + assigned("", "arizuko-bot") + `,"review":{"id":3,"state":"commented","body":"fix"}`, "message"},
		{"review without text on a PR assigned to the bot", "pull_request_review",
			`"action":"submitted",` + assigned("", "arizuko-bot") + `,"review":{"id":3,"state":"approved","body":""}`, "pull_request_review"},
		{"PR opened already assigned to the bot", "pull_request",
			`"action":"opened",` + assigned("hello", "arizuko-bot"), "message"},
		{"PR opened assigned to someone else", "pull_request",
			`"action":"opened",` + assigned("hello", "alice"), "message"},
		{"PR synchronized while assigned to the bot", "pull_request",
			`"action":"synchronize",` + assigned("", "arizuko-bot"), "pull_request"},
		{"PR labeled while assigned to the bot", "pull_request",
			`"action":"labeled",` + assigned("", "arizuko-bot"), "pull_request"},
		{"PR closed unmerged while assigned to the bot", "pull_request",
			`"action":"closed",` + assigned("", "arizuko-bot"), "pull_request"},
		{"approval without text", "pull_request_review",
			`"action":"submitted",` + pr("") + `,"review":{"id":3,"state":"approved","body":""}`, "pull_request_review"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			msg, drop, err := mapEvent(ingress.GitHubSourceApp, "x", c.event, "d", body(c.payload), fixedNow, botLogin)
			if err != nil || drop != "" {
				t.Fatalf("err=%v drop=%q", err, drop)
			}
			if msg.Verb != c.verb {
				t.Errorf("verb = %q, want %q", msg.Verb, c.verb)
			}
		})
	}
}

func TestMapEvent_BotAuthoredConversation(t *testing.T) {
	events := []struct {
		name, event, payload, jid string
	}{
		{"PR comment", "issue_comment", `"action":"created","issue":{"number":9,"user":%s,"pull_request":{}},"comment":{"id":1,"body":"please fix"}`, "github:kronael/arizuko/pr/9"},
		{"issue comment", "issue_comment", `"action":"created","issue":{"number":9,"user":%s},"comment":{"id":1,"body":"please fix"}`, "github:kronael/arizuko/issue/9"},
		{"inline comment", "pull_request_review_comment", `"action":"created","pull_request":{"number":9,"user":%s},"comment":{"id":2,"body":"please fix"}`, "github:kronael/arizuko/pr/9"},
		{"submitted review", "pull_request_review", `"action":"submitted","pull_request":{"number":9,"user":%s},"review":{"id":3,"state":"commented","body":"please fix"}`, "github:kronael/arizuko/pr/9"},
	}
	cases := []struct {
		name, author, login, sender, senderType, verb, drop string
	}{
		{"bot author", `{"login":"arizuko-bot"}`, botLogin, "rhias", "User", "mention", ""},
		{"bot author case", `{"login":"ARIZUKO-BOT"}`, botLogin, "rhias", "User", "mention", ""},
		{"human author", `{"login":"alice"}`, botLogin, "rhias", "User", "message", ""},
		{"longer author login", `{"login":"arizuko-bot-helper"}`, botLogin, "rhias", "User", "message", ""},
		{"missing author", `null`, botLogin, "rhias", "User", "message", ""},
		{"empty login and author", `{}`, "", "rhias", "User", "message", ""},
		{"unresolved login", `{"login":"arizuko-bot"}`, "", "rhias", "User", "message", ""},
		{"own comment", `{"login":"arizuko-bot"}`, botLogin, "ARIZUKO-BOT", "User", "", "self"},
		{"other bot sender", `{"login":"arizuko-bot"}`, botLogin, "review-bot", "Bot", "", "bot"},
	}
	for _, event := range events {
		for _, c := range cases {
			t.Run(event.name+"/"+c.name, func(t *testing.T) {
				raw := body(fmt.Sprintf(event.payload, c.author))
				raw = []byte(strings.Replace(string(raw), `"login":"rhias","type":"User"`, fmt.Sprintf(`"login":%q,"type":%q`, c.sender, c.senderType), 1))
				msg, drop, err := mapEvent(ingress.GitHubSourceApp, "x", event.event, "d", raw, fixedNow, c.login)
				if err != nil || drop != c.drop {
					t.Fatalf("err=%v drop=%q, want drop=%q", err, drop, c.drop)
				}
				if msg.Verb != c.verb {
					t.Errorf("verb=%q, want %q", msg.Verb, c.verb)
				}
				if drop == "" && msg.ChatJID != event.jid {
					t.Errorf("ChatJID=%q, want %q", msg.ChatJID, event.jid)
				}
			})
		}
	}
}

func TestMapEvent_BotAuthoredConversationActions(t *testing.T) {
	pr := `"pull_request":{"number":9,"user":{"login":"arizuko-bot"}}`
	issue := `"issue":{"number":9,"user":{"login":"arizuko-bot"}}`
	comment := `"comment":{"id":1,"body":"please fix"}`
	cases := []struct {
		name, event, payload, verb string
	}{
		{"edited PR comment", "issue_comment", `"action":"edited",` + strings.TrimSuffix(issue, "}") + `,"pull_request":{}},` + comment, "mention"},
		{"edited issue comment", "issue_comment", `"action":"edited",` + issue + `,` + comment, "mention"},
		{"edited inline comment", "pull_request_review_comment", `"action":"edited",` + pr + `,` + comment, "mention"},
		{"deleted PR comment", "issue_comment", `"action":"deleted",` + strings.TrimSuffix(issue, "}") + `,"pull_request":{}},` + comment, "issue_comment"},
		{"deleted issue comment", "issue_comment", `"action":"deleted",` + issue + `,` + comment, "issue_comment"},
		{"deleted inline comment", "pull_request_review_comment", `"action":"deleted",` + pr + `,` + comment, "pull_request_review_comment"},
		{"approval with body", "pull_request_review", `"action":"submitted",` + pr + `,"review":{"state":"approved","body":"please fix"}`, "mention"},
		{"changes requested with body", "pull_request_review", `"action":"submitted",` + pr + `,"review":{"state":"changes_requested","body":"please fix"}`, "mention"},
		{"empty review", "pull_request_review", `"action":"submitted",` + pr + `,"review":{"state":"commented","body":""}`, "pull_request_review"},
		{"empty approval", "pull_request_review", `"action":"submitted",` + pr + `,"review":{"state":"approved","body":""}`, "pull_request_review"},
		{"blank changes requested", "pull_request_review", `"action":"submitted",` + pr + `,"review":{"state":"changes_requested","body":"  "}`, "pull_request_review"},
		{"edited review", "pull_request_review", `"action":"edited",` + pr + `,"review":{"state":"commented","body":"please fix"}`, "message"},
		{"dismissed review", "pull_request_review", `"action":"dismissed",` + pr + `,"review":{"state":"approved","body":"please fix"}`, "pull_request_review"},
		{"PR state", "pull_request", `"action":"synchronize",` + pr, "pull_request"},
		{"issue state", "issues", `"action":"closed",` + issue, "issues"},
		{"review thread state", "pull_request_review_thread", `"action":"resolved",` + pr, "pull_request_review_thread"},
		{"check run", "check_run", `"action":"completed",` + pr + `,"check_run":{"status":"completed","conclusion":"failure"}`, "check_run"},
		{"check suite", "check_suite", `"action":"completed",` + pr + `,"check_suite":{"status":"completed","conclusion":"failure"}`, "check_suite"},
		{"workflow run", "workflow_run", `"action":"completed",` + pr + `,"workflow_run":{"status":"completed","conclusion":"failure"}`, "workflow_run"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			msg, drop, err := mapEvent(ingress.GitHubSourceApp, "x", c.event, "d", body(c.payload), fixedNow, botLogin)
			if err != nil || drop != "" || msg.Verb != c.verb {
				t.Errorf("verb=%q drop=%q err=%v, want verb=%q", msg.Verb, drop, err, c.verb)
			}
		})
	}
	for _, state := range []string{"approved", "changes_requested"} {
		for _, sender := range []struct{ login, kind string }{{"ARIZUKO-BOT", "User"}, {"review-bot", "Bot"}} {
			t.Run(state+"/"+sender.login, func(t *testing.T) {
				raw := body(`"action":"submitted",` + pr + `,"review":{"state":"` + state + `","body":"please fix"}`)
				raw = []byte(strings.Replace(string(raw), `"login":"rhias","type":"User"`, fmt.Sprintf(`"login":%q,"type":%q`, sender.login, sender.kind), 1))
				msg, drop, err := mapEvent(ingress.GitHubSourceApp, "x", "pull_request_review", "d", raw, fixedNow, botLogin)
				if err != nil || drop != "" || msg.Verb != "pull_request_review" {
					t.Errorf("verb=%q drop=%q err=%v, want pull_request_review", msg.Verb, drop, err)
				}
			})
		}
	}
}

// Without a login (ingress-only gitd) nothing is a mention, and an empty login
// does not match an empty reviewer.
func TestMapEvent_NoLoginNoMention(t *testing.T) {
	for event, payload := range map[string]string{
		"pull_request":  `"action":"review_requested","requested_reviewer":{"login":""},` + strings.Replace(prFields, "%s", "@ cc", 1),
		"issue_comment": `"action":"created","issue":{"number":9,"title":"t"},"comment":{"id":1,"body":"@ hi"}`,
	} {
		msg, _, err := mapEvent(ingress.GitHubSourceApp, "x", event, "d", body(payload), fixedNow, "")
		if err != nil || msg.Verb == "mention" {
			t.Errorf("%s: verb=%q err=%v", event, msg.Verb, err)
		}
	}
}

// An unresolved login makes assignment unreadable too: a conversation assigned
// to the bot, or to an account with an empty login, is a message.
func TestMapEvent_NoLoginAssignedIsMessage(t *testing.T) {
	for _, login := range []string{"arizuko-bot", ""} {
		payload := `"action":"created",` + issueAssigned(login) + `,"comment":{"id":1,"body":"hello"}`
		msg, _, err := mapEvent(ingress.GitHubSourceApp, "x", "issue_comment", "d", body(payload), fixedNow, "")
		if err != nil || msg.Verb != "message" {
			t.Errorf("assignee %q: verb=%q err=%v, want message", login, msg.Verb, err)
		}
	}
}

// A mention reaches the folder through the rows `add` seeds, and the ambient
// events beside it still observe.
func TestMapEvent_MentionTriggersAmbientObserves(t *testing.T) {
	routes, err := ingress.GitHubSourceRoutes("app/x", "eng")
	if err != nil {
		t.Fatal(err)
	}
	for action, want := range map[string]string{"review_requested": "", "synchronize": "observe"} {
		payload := `"action":"` + action + `","requested_reviewer":{"login":"arizuko-bot"},` + strings.Replace(prFields, "%s", "", 1)
		msg, _, err := mapEvent(ingress.GitHubSourceApp, "x", "pull_request", "d", body(payload), fixedNow, botLogin)
		if err != nil {
			t.Fatal(err)
		}
		if got := resolve(routes, msg); got.Folder != "eng" || got.Mode != want {
			t.Errorf("%s resolved to %+v, want eng mode %q", action, got, want)
		}
	}
}

// An edit or deletion notification of a reply carries no ReplyTo: routd
// promotes a reply to a bot comment into a mention, and the spec says an edit
// or a deletion starts no turn.
func TestMapEvent_ReviewCommentReplyToOnlyWhenCreated(t *testing.T) {
	created := fixture(t, "pull_request_review_comment_created")
	for _, c := range []struct{ action, replyTo string }{
		{"created", "gh-rc5678901200"},
		{"edited", ""},
		{"deleted", ""},
	} {
		body := []byte(strings.Replace(string(created), `"action": "created"`, `"action": "`+c.action+`"`, 1))
		msg, drop, err := mapEvent(ingress.GitHubSourceApp, "arizuko-krons", "pull_request_review_comment", "d-"+c.action, body, fixedNow, "")
		if err != nil || drop != "" {
			t.Fatalf("%s: err=%v drop=%q", c.action, err, drop)
		}
		if msg.ReplyTo != c.replyTo {
			t.Errorf("%s: reply_to=%q want %q", c.action, msg.ReplyTo, c.replyTo)
		}
	}
}

const (
	repoURL = "https://github.com/kronael/arizuko"
	hunk    = "```diff\n@@ -1,4 +1,12 @@\n+func verifySignature(secret, header string, body []byte) error {\n" +
		"+\tmac := hmac.New(sha256.New, []byte(secret))\n+\tmac.Write(body)\n+\treturn compare(mac.Sum(nil), header)\n```"
)

// Every mapped message opens with the location header of gitd/README.md, and the
// id in it is the id of the row.
func TestMapEvent_LocationHeader(t *testing.T) {
	for _, c := range []struct{ file, event, want string }{
		{"issue_comment_created", "issue_comment",
			"[github kind=issue_comment id=gh-c4567890123 url=" + repoURL + "/pull/12#issuecomment-4567890123]\n\n" +
				"@arizuko can you review the signature check in verify.go?"},
		{"pull_request_review_submitted", "pull_request_review",
			"[github kind=pull_request_review id=gh-r6789012345 review=gh-r6789012345 state=changes_requested url=" +
				repoURL + "/pull/12#pullrequestreview-6789012345]\n\nkronael review (changes_requested) on PR #12\n\nTwo comments inline; the empty-secret case needs a test."},
		{"pull_request_review_comment_created", "pull_request_review_comment",
			"[github kind=pull_request_review_comment id=gh-rc5678901234 thread=gh-rc5678901200 review=gh-r6789012345 " +
				"path=gitd/verify.go lines=10-12 side=RIGHT url=" + repoURL + "/pull/12#discussion_r5678901234]\n" + hunk +
				"\n\nConstant-time compare — good. Also reject an empty secret."},
		{"pull_request_review_comment_suggestion", "pull_request_review_comment",
			"[github kind=pull_request_review_comment id=gh-rc5678901300 thread=gh-rc5678901300 review=gh-r6789012345 " +
				"path=gitd/verify.go lines=11 side=RIGHT url=" + repoURL + "/pull/12#discussion_r5678901300]\n" + hunk +
				"\n\n```suggestion\n```"},
		{"pull_request_review_comment_outdated", "pull_request_review_comment",
			"[github kind=pull_request_review_comment id=gh-rc5678901400 thread=gh-rc5678901200 review=gh-r6789012345 " +
				"path=gitd/verify.go lines=10-12 outdated=true side=RIGHT url=" + repoURL + "/pull/12#discussion_r5678901234]\n" + hunk +
				"\n\nConstant-time compare — good. Also reject an empty secret."},
		{"issues_opened", "issues",
			"[github kind=issues id=gh-dd-issues_opened url=" + repoURL + "/issues/3]\n\n" +
				"opened issue #3: gitd: GitHub events as messages\n\nA repo's events should reach the agent as ordinary messages."},
	} {
		msg := mapFixture(t, ingress.GitHubSourceApp, "arizuko-krons", c.event, c.file)
		if msg.Content != c.want {
			t.Errorf("%s: content\n got %q\nwant %q", c.file, msg.Content, c.want)
		}
		if first, _, _ := strings.Cut(msg.Content, "]"); !strings.Contains(first, " id="+msg.ID+" ") && !strings.HasSuffix(first, " id="+msg.ID) {
			t.Errorf("%s: header id differs from row id %q: %q", c.file, msg.ID, first)
		}
	}
}

// The hunk is cut to its last 20 lines, and a fence never ends early on a
// backtick run inside the hunk.
func TestMapEvent_LocationHeaderHunk(t *testing.T) {
	var lines []string
	for i := range 30 {
		lines = append(lines, fmt.Sprintf("+line %d", i))
	}
	lines = append(lines, "+```go")
	raw := fixture(t, "pull_request_review_comment_suggestion")
	body := strings.Replace(string(raw), `"diff_hunk": "@@ -1,4 +1,12 @@\n+func verifySignature(secret, header string, body []byte) error {\n+\tmac := hmac.New(sha256.New, []byte(secret))\n+\tmac.Write(body)\n+\treturn compare(mac.Sum(nil), header)"`,
		`"diff_hunk": "`+strings.Join(lines, `\n`)+`"`, 1)
	msg, _, err := mapEvent(ingress.GitHubSourceApp, "arizuko-krons", "pull_request_review_comment", "d", []byte(body), fixedNow, "")
	if err != nil {
		t.Fatal(err)
	}
	_, block, _ := strings.Cut(msg.Content, "\n")
	block, _, _ = strings.Cut(block, "\n\n")
	got := strings.Split(block, "\n")
	if got[0] != "````diff" || got[len(got)-1] != "````" || len(got) != 22 || got[1] != "+line 11" || got[20] != "+```go" {
		t.Errorf("hunk block = %q", block)
	}
}
