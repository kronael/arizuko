package routd

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	runedv1 "github.com/kronael/arizuko/runed/api/v1"
	"github.com/kronael/arizuko/store/chats"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/schema"
)

const interactiveTurn = "0b1c2d3e-4f50-4a6b-8c7d-9e0f1a2b3c4d"

type interactiveRig struct {
	db      *DB
	handler http.Handler
	gateway *fakeGateway
	run     func(context.Context, runedv1.RunRequest) (runedv1.RunOutcome, error)
	loop    *Loop
}

func newInteractiveRig(t *testing.T, v Verifier) *interactiveRig {
	t.Helper()
	db := memDB(t)
	gateway, url := newFakeGateway(t)
	rig := &interactiveRig{db: db, gateway: gateway}
	rig.loop = NewLoop(db, runnerFn(func(ctx context.Context, req runedv1.RunRequest) (runedv1.RunOutcome, error) {
		return rig.run(ctx, req)
	}), LoopConfig{GroupsDir: t.TempDir(), RunTimeout: 20 * time.Minute, GatewayURL: url, GatewayKey: "sk-master"})
	rig.loop.StopQueue()
	rig.handler = NewServer(db, rig.loop, &recChannel{}, v, 0, "").Handler()
	rig.run = func(context.Context, runedv1.RunRequest) (runedv1.RunOutcome, error) {
		return runedv1.RunOutcome{RunID: "r1", Outcome: runedv1.OutcomeOK}, nil
	}
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
		t.Fatal(err)
	}
	return rig
}

func (r *interactiveRig) post(t *testing.T, ctx context.Context, body map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	raw, _ := json.Marshal(body)
	req := httptest.NewRequest("POST", "/v1/interactive_runs", strings.NewReader(string(raw))).WithContext(ctx)
	rec := httptest.NewRecorder()
	r.handler.ServeHTTP(rec, req)
	return rec
}

func runsToken() fakeVerifier {
	return fakeVerifier{sub: "user:cli", scope: []string{"runs:run"}, folder: "demo"}
}

func interactiveBody(over map[string]string) map[string]string {
	body := map[string]string{"folder": "demo", "topic": "", "turn_id": interactiveTurn}
	for k, v := range over {
		body[k] = v
	}
	return body
}

func TestInteractiveRunAnswers(t *testing.T) {
	tests := []struct {
		name  string
		body  map[string]string
		setup func(*interactiveRig)
		want  int
	}{
		{"ok", nil, nil, 200},
		{"bad harness", map[string]string{"harness": "gemini"}, nil, 400},
		{"bad turn_id", map[string]string{"turn_id": "not-a-uuid"}, nil, 400},
		{"bad folder", map[string]string{"folder": "../x"}, nil, 400},
		{"other folder", map[string]string{"folder": "other"}, nil, 403},
		{"unknown folder", map[string]string{"folder": "demo/missing"}, nil, 404},
		{"no session", map[string]string{"topic": "fresh"}, nil, 409},
		{"agent is not ant", nil, func(r *interactiveRig) {
			if err := groups.SetGroupSettings(r.db.Store, "demo", map[string]json.RawMessage{"agent": json.RawMessage(`"other"`)}); err != nil {
				t.Fatal(err)
			}
		}, 409},
		{"busy", nil, func(r *interactiveRig) {
			r.run = func(context.Context, runedv1.RunRequest) (runedv1.RunOutcome, error) {
				return runedv1.RunOutcome{Busy: true}, nil
			}
		}, 409},
		{"runed down", nil, func(r *interactiveRig) {
			r.run = func(context.Context, runedv1.RunRequest) (runedv1.RunOutcome, error) {
				return runedv1.RunOutcome{}, errors.New("connection refused")
			}
		}, 503},
		{"runed refuses", nil, func(r *interactiveRig) {
			r.run = func(context.Context, runedv1.RunRequest) (runedv1.RunOutcome, error) {
				return runedv1.RunOutcome{}, &runedv1.APIError{Status: 422, Code: "invalid", Msg: "no"}
			}
		}, 422},
		{"gateway down", nil, func(r *interactiveRig) { r.gateway.mintStatus = 500 }, 503},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rig := newInteractiveRig(t, runsToken())
			if err := chats.SetSession(rig.db.Store, "demo", "", "sess-main"); err != nil {
				t.Fatal(err)
			}
			if tc.setup != nil {
				tc.setup(rig)
			}
			rec := rig.post(t, t.Context(), interactiveBody(tc.body))
			if rec.Code != tc.want {
				t.Fatalf("status = %d want %d body=%s", rec.Code, tc.want, rec.Body.String())
			}
		})
	}
}

func TestInteractiveRunRequiresRunsScope(t *testing.T) {
	rig := newInteractiveRig(t, fakeVerifier{sub: "user:cli", scope: []string{"messages:write"}, folder: "demo"})
	if rec := rig.post(t, t.Context(), interactiveBody(nil)); rec.Code != 403 {
		t.Fatalf("status = %d want 403", rec.Code)
	}
}

func TestInteractiveRunPassesTheOutcome(t *testing.T) {
	rig := newInteractiveRig(t, runsToken())
	if err := chats.SetSession(rig.db.Store, "demo", "", "sess-main"); err != nil {
		t.Fatal(err)
	}
	rig.run = func(context.Context, runedv1.RunRequest) (runedv1.RunOutcome, error) {
		return runedv1.RunOutcome{RunID: "r9", Outcome: runedv1.OutcomeError, Error: "ant exited 3"}, nil
	}
	rec := rig.post(t, t.Context(), interactiveBody(nil))
	var out runedv1.RunOutcome
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.RunID != "r9" || out.Outcome != runedv1.OutcomeError || out.Error != "ant exited 3" {
		t.Fatalf("outcome = %+v", out)
	}
}

// The interactive request is dispatchRun's for the same folder, but for the
// session read, the prompt, the gateway key, the harness and the flag.
func TestInteractiveRunRequestEqualsAChatTurns(t *testing.T) {
	rig := newInteractiveRig(t, runsToken())
	if err := chats.SetSession(rig.db.Store, "demo", "", "sess-main"); err != nil {
		t.Fatal(err)
	}
	var got, chat runedv1.RunRequest
	rig.run = func(_ context.Context, req runedv1.RunRequest) (runedv1.RunOutcome, error) {
		got = req
		return runedv1.RunOutcome{Outcome: runedv1.OutcomeOK}, nil
	}
	if rec := rig.post(t, t.Context(), interactiveBody(nil)); rec.Code != 200 {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	rig.run = func(_ context.Context, req runedv1.RunRequest) (runedv1.RunOutcome, error) {
		chat = req
		return runedv1.RunOutcome{Outcome: runedv1.OutcomeOK}, nil
	}
	if _, err := rig.loop.dispatchRun(context.Background(), "demo", "", "", interactiveTurn, "user:cli", "hello", false, false, "sk-x"); err != nil {
		t.Fatal(err)
	}

	if !got.Interactive || got.SessionID != "sess-main" || got.ModelGatewayKey != "sk-minted-1" {
		t.Fatalf("interactive request = %+v", got)
	}
	if chat.Interactive || chat.MessageBatch != "hello" || chat.SessionID != "sess-main" {
		t.Fatalf("chat request = %+v", chat)
	}
	got.Interactive, got.ModelGatewayKey = false, ""
	chat.MessageBatch, chat.ModelGatewayKey = "", ""
	gotJSON, _ := json.Marshal(got)
	chatJSON, _ := json.Marshal(chat)
	if string(gotJSON) != string(chatJSON) {
		t.Fatalf("requests differ:\ninteractive %s\nchat        %s", gotJSON, chatJSON)
	}
}

func TestInteractiveRunHarnessStartsFresh(t *testing.T) {
	rig := newInteractiveRig(t, runsToken())
	if err := chats.SetSession(rig.db.Store, "demo", "", "sess-main"); err != nil {
		t.Fatal(err)
	}
	var got runedv1.RunRequest
	rig.run = func(_ context.Context, req runedv1.RunRequest) (runedv1.RunOutcome, error) {
		got = req
		return runedv1.RunOutcome{Outcome: runedv1.OutcomeOK}, nil
	}
	if rec := rig.post(t, t.Context(), interactiveBody(map[string]string{"harness": "codex"})); rec.Code != 200 {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	if string(got.Harness) != `{"backend":"codex"}` || got.SessionID != "" {
		t.Fatalf("harness %s session %q, want {\"backend\":\"codex\"} and no session", got.Harness, got.SessionID)
	}
}

func TestInteractiveRunRevokesItsKeyAfterTheCallerGoes(t *testing.T) {
	rig := newInteractiveRig(t, runsToken())
	if err := chats.SetSession(rig.db.Store, "demo", "", "sess-main"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	rig.run = func(ctx context.Context, _ runedv1.RunRequest) (runedv1.RunOutcome, error) {
		cancel()
		<-ctx.Done()
		return runedv1.RunOutcome{}, ctx.Err()
	}
	rec := rig.post(t, ctx, interactiveBody(nil))
	if rec.Code != 503 {
		t.Fatalf("status = %d want 503", rec.Code)
	}
	if _, deleted := rig.gateway.snapshot(); len(deleted) != 1 || deleted[0] != "sk-minted-1" {
		t.Fatalf("revoked keys = %v, want [sk-minted-1]", deleted)
	}
}

func TestInvalidGroupAgentTextNamesItOnce(t *testing.T) {
	rig := newInteractiveRig(t, runsToken())
	if err := chats.SetSession(rig.db.Store, "demo", "", "sess-main"); err != nil {
		t.Fatal(err)
	}
	if err := rig.db.WriteEntities(t.Context(), nil, objstore.Write{Op: objstore.Merge, Entity: schema.Groups,
		Key: objstore.Key{Partition: schema.OwnerRoutd, Sort: "demo"}, Attrs: map[string]string{"config": `{"agent":"../bad"}`}}); err != nil {
		t.Fatal(err)
	}
	out, err := rig.loop.dispatchRun(t.Context(), "demo", "", "", interactiveTurn, "user:cli", "hello", false, false, "sk-x")
	if err != nil || strings.Count(out.Error, "invalid group agent") != 1 {
		t.Fatalf("outcome error %q err %v", out.Error, err)
	}
}

// An attach holds its topic's reservation from the session read to the run's end,
// so a chat turn of that topic waits and cannot replace the session under it.
func TestInteractiveRunHoldsItsTopic(t *testing.T) {
	rig := newInteractiveRig(t, runsToken())
	if err := chats.SetSession(rig.db.Store, "demo", "", "sess-main"); err != nil {
		t.Fatal(err)
	}
	var reservedDuringRun bool
	rig.run = func(context.Context, runedv1.RunRequest) (runedv1.RunOutcome, error) {
		reservedDuringRun = rig.loop.q.Reserve("chat", "demo", "", false, "t-chat")
		return runedv1.RunOutcome{Outcome: runedv1.OutcomeOK}, nil
	}
	if rec := rig.post(t, t.Context(), interactiveBody(nil)); rec.Code != 200 {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	if reservedDuringRun {
		t.Fatal("a chat turn took the topic during the attach")
	}
	if !rig.loop.q.Reserve("chat", "demo", "", false, "t-chat") {
		t.Fatal("the topic stayed held after the attach")
	}
}

// A chat turn running on the topic refuses the attach before any session is read.
func TestInteractiveRunRefusedWhileAChatTurnHoldsTheTopic(t *testing.T) {
	rig := newInteractiveRig(t, runsToken())
	if err := chats.SetSession(rig.db.Store, "demo", "", "sess-main"); err != nil {
		t.Fatal(err)
	}
	if !rig.loop.q.Reserve("chat", "demo", "", false, "t-chat") {
		t.Fatal("reserve")
	}
	rig.run = func(context.Context, runedv1.RunRequest) (runedv1.RunOutcome, error) {
		t.Error("runner called while a chat turn held the topic")
		return runedv1.RunOutcome{}, nil
	}
	if rec := rig.post(t, t.Context(), interactiveBody(nil)); rec.Code != 409 {
		t.Fatalf("status = %d want 409", rec.Code)
	}
}
