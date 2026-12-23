package routd

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kronael/arizuko/container"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/groupfolder"
	"github.com/kronael/arizuko/ipc"
	apiv1 "github.com/kronael/arizuko/routd/api/v1"
	"github.com/kronael/arizuko/runed"
	runedv1 "github.com/kronael/arizuko/runed/api/v1"
	runedtest "github.com/kronael/arizuko/runed/testutil"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/turns"
)

func runVoluntaryMainFixture(t *testing.T) (*DB, *recChannel, []string, string) {
	t.Helper()
	bun, err := exec.LookPath("bun")
	if err != nil {
		t.Skip("bun is required for the entrypoint fixture")
	}
	db := memDB(t)
	dl := &recChannel{}
	srv := NewServer(db, nil, dl, nil, 0, "")
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"first", "second"} {
		if _, err := turns.OpenTurnContext(db.Store, id, "demo", "", "tg:1", "u1", "", nil); err != nil {
			t.Fatal(err)
		}
		if err := turns.SetTurnAddressed(db.Store, id, true); err != nil {
			t.Fatal(err)
		}
	}
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "run/ipc"), 0o700); err != nil {
		t.Fatal(err)
	}
	bound := turnMCP{folder: "demo", chatJID: "tg:1", turnID: "first", trigger: "u1"}
	fns := srv.buildRoutdFns(bound)
	var mu sync.Mutex
	var submitted []string
	fns.SubmitTurn = func(folder string, result ipc.TurnResult) (ipc.TurnAck, error) {
		mu.Lock()
		submitted = append(submitted, result.TurnID)
		mu.Unlock()
		return srv.mcpSubmitTurn(folder, result)
	}
	stop, err := ipc.ServeMCP(filepath.Join(root, "run/ipc/gated.sock"), fns, srv.buildStoreFns(bound), "demo", true, 0, "")
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	source, err := filepath.Abs("../ant/src")
	if err != nil {
		t.Fatal(err)
	}
	preload, err := filepath.Abs("../ant/testdata/voluntary-main.ts")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bun, "--preload", preload, filepath.Join(source, "index.ts"))
	cmd.Env = append(os.Environ(), "VOLUNTARY_FIXTURE_ROOT="+root, "VOLUNTARY_FIXTURE_SOURCE="+source, "VOLUNTARY_FIXTURE_MODE=submit-nudge")
	cmd.Env = append(cmd.Env, "ARIZUKO_QUERY_TIMEOUT_MS="+strconv.FormatInt(core.RunTimeout().Milliseconds(), 10))
	cmd.Stdin = strings.NewReader(`{"prompt":"first request","messageId":"first","groupFolder":"demo","chatJid":"tg:1"}`)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("entrypoint: %v\n%s", err, output)
	}
	mu.Lock()
	defer mu.Unlock()
	return db, dl, submitted, string(output)
}

// A successful empty submission must resume the real entrypoint with the same
// broker binding, deliver explicitly, and record exactly one final completion.
func TestVoluntaryReplyMainContinuesSubmissionNudge(t *testing.T) {
	db, dl, submitted, output := runVoluntaryMainFixture(t)
	tc, _ := turns.TurnContextOf(db.Store, "first")
	if len(submitted) != 2 || submitted[0] != "first" || submitted[1] != "first" || tc.Nudged != 1 || tc.State != "done" || !db.TurnResultRecorded("demo", "first") {
		t.Fatalf("submission nudge lost its binding: submissions=%q context=%+v\n%s", submitted, tc, output)
	}
	if len(dl.sends) != 1 || dl.sends[0].text != "first answer" {
		t.Fatalf("deliveries=%+v\n%s", dl.sends, output)
	}
}

// Two inbound turns use separate manager admissions and exact broker bindings.
func TestVoluntaryReplyQueuedInputKeepsAuthoritativeTurn(t *testing.T) {
	bun, err := exec.LookPath("bun")
	if err != nil {
		t.Fatal(err)
	}
	source, err := filepath.Abs("../ant/src")
	if err != nil {
		t.Fatal(err)
	}
	preload, err := filepath.Abs("../ant/testdata/voluntary-main.ts")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	cfg := &core.Config{
		Name: "fixture", Timezone: "UTC", ProjectRoot: root,
		HostAppDir: filepath.Join(root, "app"),
		GroupsDir:  filepath.Join(root, "groups"),
		IpcDir:     filepath.Join(root, "ipc"), WebDir: filepath.Join(root, "web"),
	}
	for _, dir := range []string{"ant/output-styles", "ant/skills/migrate"} {
		if err := os.MkdirAll(filepath.Join(cfg.HostAppDir, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	folders := &groupfolder.Resolver{GroupsDir: cfg.GroupsDir, IpcDir: cfg.IpcDir}
	db := memDB(t)
	manifest, skills, err := container.InstallPackage(root, "../ant", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.PutInstalledPackage(InstalledPackage{
		Name: manifest.Name, Source: "ant", Revision: "release",
		Manifest: map[string][]string{"skill": skills},
	}); err != nil {
		t.Fatal(err)
	}
	runDB := runedtest.Open(t)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	started := make(chan struct{})
	release := make(chan struct{})
	var ids, outputs []string
	runtime := runedtest.FakeRuntime{Fn: func(ctx context.Context, turn runed.Turn) runed.RunResult {
		var frame struct {
			MessageID string `json:"messageId"`
		}
		if err := json.Unmarshal(turn.Stdin, &frame); err != nil {
			return runed.RunResult{Outcome: runedv1.OutcomeError, Error: err.Error(), Terminal: true}
		}
		ids = append(ids, frame.MessageID)
		if frame.MessageID == "first" {
			close(started)
			select {
			case <-release:
			case <-ctx.Done():
				return runed.RunResult{Outcome: runedv1.OutcomeError, Error: ctx.Err().Error(), Terminal: true}
			}
		}
		cmd := exec.CommandContext(ctx, bun, "--preload", preload, filepath.Join(source, "index.ts"))
		cmd.Env = append(os.Environ(),
			"VOLUNTARY_FIXTURE_ROOT="+root, "VOLUNTARY_FIXTURE_SOURCE="+source,
			"VOLUNTARY_FIXTURE_SOCKET="+groupfolder.IpcSocket(groupfolder.TurnIpcDir(filepath.Join(cfg.IpcDir, "demo"), frame.MessageID)),
			"VOLUNTARY_FIXTURE_MODE=lifecycle")
		for name, value := range turn.Env {
			cmd.Env = append(cmd.Env, name+"="+value)
		}
		cmd.Stdin = strings.NewReader(string(turn.Stdin))
		output, err := cmd.CombinedOutput()
		outputs = append(outputs, string(output))
		if err != nil {
			return runed.RunResult{Outcome: runedv1.OutcomeError, Error: err.Error(), Terminal: true}
		}
		return runed.RunResult{Outcome: runedv1.OutcomeOK}
	}}
	manager := runed.NewManager(runDB, runtime, runed.ManagerConfig{
		Cfg: cfg, Folders: folders,
	})
	dl := &recChannel{}
	loop := NewLoop(db, manager, LoopConfig{
		GroupsDir: cfg.GroupsDir, IpcDir: cfg.IpcDir, Channels: dl,
		RunTimeout: 60 * time.Second,
	})
	loop.StopQueue()
	srv := NewServer(db, loop, dl, nil, 0, "")
	loop.BindServer(srv)
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
		t.Fatal(err)
	}
	handler := srv.Handler()
	doJSON(t, handler, "PUT", "/v1/routes", "", map[string]any{
		"routes": []apiv1.Route{{Match: "platform=telegram", Target: "demo"}},
	})
	ingest := func(id string) {
		rec := doJSON(t, handler, "POST", "/v1/messages", "", apiv1.Message{
			ID: id, ChatJID: "telegram:1", Sender: "u1", Content: id + " request", Verb: "mention",
		})
		if rec.Code != 200 {
			t.Fatalf("ingest %s: %d %s", id, rec.Code, rec.Body.String())
		}
		appendAccepted(t, srv, "telegram:1")
	}
	ingest("first")
	done := make(chan error, 1)
	go func() {
		err := loop.processGroupMessages("telegram:1")
		done <- err
	}()
	select {
	case <-started:
	case err := <-done:
		t.Fatalf("first turn never reached the runtime: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	ingest("second")
	busy, err := manager.Run(ctx, runedv1.RunRequest{
		Folder: "demo", TurnID: "second", MessageBatch: "second request",
	})
	close(release)
	if firstErr := <-done; firstErr != nil {
		t.Fatal(firstErr)
	}
	if err != nil || !busy.Busy {
		t.Fatalf("fresh turn entered the active run: out=%+v err=%v\n%s", busy, err, outputs)
	}
	if !db.TurnResultRecorded("demo", "first") || db.TurnResultRecorded("demo", "second") {
		t.Fatalf("follow-up completed before refeed\n%s", outputs)
	}
	pending, err := messages.NewMessagesForChat(context.Background(), db.Store, "telegram:1", db.GetAgentCursor("telegram:1"), pollBatch)
	latest := newestUserIdx(pending)
	if err != nil || latest < 0 || pending[latest].ID != "second" {
		t.Fatalf("follow-up not retained above the cursor: pending=%+v err=%v", pending, err)
	}
	if err := loop.processGroupMessages("telegram:1"); err != nil {
		t.Fatal(err)
	}
	if strings.Join(ids, ",") != "first,second" {
		t.Fatalf("rendered identities=%q\n%s", ids, outputs)
	}
	for _, id := range []string{"first", "second"} {
		turn, ok := turns.TurnContextOf(db.Store, id)
		if !ok || turn.State != "done" || turn.Nudged != 1 || !db.TurnResultRecorded("demo", id) {
			t.Fatalf("turn %s did not close under its own binding: %+v\n%s", id, turn, outputs)
		}
	}
	first, _ := turns.TurnContextOf(db.Store, "first")
	second, _ := turns.TurnContextOf(db.Store, "second")
	if first.RunID == "" || second.RunID == "" || first.RunID == second.RunID {
		t.Fatalf("turns share a run: first=%+v second=%+v", first, second)
	}
	if len(dl.sends) != 2 || dl.sends[0].text != "first answer" || dl.sends[1].text != "second answer" {
		t.Fatalf("deliveries=%+v\n%s", dl.sends, outputs)
	}
}

// The real entrypoint ends on a retryable harness failure and routd's retry
// takes the turn: nothing it submitted has closed it.
func TestRetryableFailureMainLeavesTurnToRetry(t *testing.T) {
	bun, err := exec.LookPath("bun")
	if err != nil {
		t.Skip("bun is required for the entrypoint fixture")
	}
	source, err := filepath.Abs("../ant/src")
	if err != nil {
		t.Fatal(err)
	}
	preload, err := filepath.Abs("../ant/testdata/voluntary-main.ts")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	ipcDir := filepath.Join(root, "ipc")
	db := memDB(t)
	var output []byte
	runner := runnerFn(func(ctx context.Context, req runedv1.RunRequest) (runedv1.RunOutcome, error) {
		cmd := exec.CommandContext(ctx, bun, "--preload", preload, filepath.Join(source, "index.ts"))
		cmd.Env = append(os.Environ(),
			"VOLUNTARY_FIXTURE_ROOT="+root, "VOLUNTARY_FIXTURE_SOURCE="+source,
			"VOLUNTARY_FIXTURE_SOCKET="+groupfolder.IpcSocket(groupfolder.TurnIpcDir(filepath.Join(ipcDir, "demo"), req.TurnID)),
			"VOLUNTARY_FIXTURE_MODE=transient",
			"ARIZUKO_QUERY_TIMEOUT_MS="+strconv.FormatInt(core.RunTimeout().Milliseconds(), 10))
		cmd.Stdin = strings.NewReader(`{"prompt":"request","messageId":"` + req.TurnID + `","groupFolder":"demo","chatJid":"telegram:1"}`)
		var runErr error
		output, runErr = cmd.CombinedOutput()
		if cmd.ProcessState.ExitCode() != 1 {
			return runedv1.RunOutcome{}, fmt.Errorf("entrypoint exit: %v\n%s", runErr, output)
		}
		return runedv1.RunOutcome{Outcome: runedv1.OutcomeError, Error: "Guest exited with code 1"}, nil
	})
	loop := NewLoop(db, runner, LoopConfig{IpcDir: ipcDir, Channels: &recChannel{}})
	loop.StopQueue()
	srv := NewServer(db, loop, nil, nil, 0, "")
	loop.BindServer(srv)
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
		t.Fatal(err)
	}
	doSetRoutes(t, db, []core.Route{{Match: "platform=telegram", Target: "demo"}})
	if _, err := srv.ingestMessage(apiv1.Message{ID: "dropped", ChatJID: "telegram:1", Sender: "u1", Content: "request", Verb: "mention"}, "", ""); err != nil {
		t.Fatal(err)
	}
	appendAccepted(t, srv, "telegram:1")
	if err := loop.processGroupMessages("telegram:1"); err != nil {
		t.Fatal(err)
	}
	tc, _ := turns.TurnContextOf(db.Store, "dropped")
	if tc.State != schema.TurnPendingRetry || tc.RetryCount != 1 || db.TurnResultRecorded("demo", "dropped") {
		t.Fatalf("turn=%+v, want a pending first retry and no result\n%s", tc, output)
	}
}

// A run that fails for good without submitting closes the turn for its readers:
// one result, one round_done and one failure notice.
func TestFailedRunWithoutSubmissionEndsRound(t *testing.T) {
	db := memDB(t)
	dl := &recChannel{}
	runner := runnerFn(func(context.Context, runedv1.RunRequest) (runedv1.RunOutcome, error) {
		return runedv1.RunOutcome{Outcome: runedv1.OutcomeError, Error: "Guest exited with code 1", Terminal: true}, nil
	})
	loop := NewLoop(db, runner, LoopConfig{Channels: dl})
	loop.StopQueue()
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
		t.Fatal(err)
	}
	doSetRoutes(t, db, []core.Route{{Match: "platform=slack", Target: "demo"}})
	if err := db.PutMessage(core.Message{ID: "lost", ChatJID: "slack:T/A/U", Sender: "u", Content: "hi", Timestamp: time.Now().UTC(), Verb: "message"}); err != nil {
		t.Fatal(err)
	}
	if err := loop.processGroupMessages("slack:T/A/U"); err != nil {
		t.Fatal(err)
	}
	result, err := turns.GetTurnResult(db.Store, "demo", "lost")
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != "error" || len(dl.roundDoneStatuses) != 1 || len(dl.sends) != 1 {
		t.Fatalf("result=%q round_done=%q notices=%+v", result.Status, dl.roundDoneStatuses, dl.sends)
	}
}
