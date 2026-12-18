package turns

import (
	"context"
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/objstore/dynstore"
	"github.com/kronael/arizuko/objstore/dynstore/dyntest"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/chats"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/routes"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/storetest"
)

func TestControlledRefusalExpiry(t *testing.T) {
	s := openTurnEntities(t)
	for _, sample := range []struct{ id, marker, want string }{
		{"refused", "current", schema.TurnRunning},
		{"old-refusal", "previous", schema.TurnExpired},
		{"ordinary", "", schema.TurnExpired},
	} {
		attrs := map[string]string{
			"folder": "demo", "chat_jid": "web:1", "state": schema.TurnRunning,
			"started_at": core.TS(time.Now().Add(-24 * time.Hour)), "attempt_id": "current",
		}
		if sample.marker != "" {
			attrs["provider_failure_attempt"] = sample.marker
		}
		storetest.Seed(t, s, schema.TurnContexts, objstore.Key{Partition: schema.OwnerRoutd, Sort: sample.id}, attrs)
		if _, err := SweepExpiredRunning(s, time.Hour); err != nil {
			t.Fatal(err)
		}
		tc, _ := TurnContextOf(s, sample.id)
		if tc.State != sample.want {
			t.Fatalf("%s state=%s, want %s", sample.id, tc.State, sample.want)
		}
	}
}

func TestControlledEightConcurrentProbeClaims(t *testing.T) {
	s := openTurnEntities(t)
	now := time.Now().UTC()
	before := TurnControlState{Phase: "open", Episode: "outage", NextProbeAt: now}
	if ok, err := WriteTurnControl(t.Context(), s, nil, before); err != nil || !ok {
		t.Fatalf("open breaker: %v %v", ok, err)
	}
	start := make(chan struct{})
	results := make(chan bool, 8)
	for i := range 8 {
		id := "candidate-" + strconv.Itoa(i)
		storetest.Seed(t, s, schema.TurnContexts, objstore.Key{Partition: schema.OwnerRoutd, Sort: id}, map[string]string{
			"folder": "demo", "state": schema.TurnPendingRetry, "attempt_id": "waiting",
			"next_attempt_at": core.TS(now),
		})
		tc, ok, err := ReadTurnContext(t.Context(), s, id)
		if err != nil || !ok {
			t.Fatalf("read %s: %v", id, err)
		}
		go func() {
			<-start
			after := before
			after.Phase, after.ProbeTurnID, after.ProbeAttemptID = "probe", id, "probe"
			ok, err := ClaimControlledTurn(t.Context(), s, tc, &TurnAdmission{AttemptID: "probe", ControlBefore: &before, ControlAfter: &after}, now)
			if err != nil {
				t.Errorf("claim %s: %v", id, err)
			}
			results <- ok
		}()
	}
	close(start)
	winners := 0
	for range 8 {
		if <-results {
			winners++
		}
	}
	control, _, err := ReadTurnControl(t.Context(), s)
	if err != nil || winners != 1 || control.Phase != "probe" || control.ProbeTurnID == "" {
		t.Fatalf("probe winners=%d control=%+v err=%v", winners, control, err)
	}
}

func TestDeferredTurnGuards(t *testing.T) {
	ctx := context.Background()
	s := openTurnEntities(t)
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	msg, err := messages.AppendMessage(s, core.Message{ID: "one", ChatJID: "web:1", Timestamp: now, Content: "input"})
	if err != nil {
		t.Fatal(err)
	}
	key, err := messages.MessageKeyOf(msg)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := OpenTurnContext(s, "turn", "demo", "topic", "web:1", "sender", "web:return", nil); err != nil || !ok {
		t.Fatalf("open: %v %v", ok, err)
	}
	tc, ok := TurnContextOf(s, "turn")
	if !ok {
		t.Fatal("missing turn")
	}
	tc.InputLast = messages.MessageCursor(msg)
	tc.InputKeys = []objstore.Key{key}
	tc.NextAttemptAt = now.Add(time.Hour)
	tc.FailureCause = "failure"
	stale := tc
	stale.AttemptID = "stale"
	if ok, err := DeferTurn(ctx, s, DeferredTurn{Turn: stale}); err != nil || ok {
		t.Fatalf("stale defer: %v %v", ok, err)
	}
	if cursor, _ := chats.AgentCursor(s, msg.ChatJID); cursor != "" {
		t.Fatalf("cursor advanced on refused defer: %q", cursor)
	}
	control := TurnControlState{Phase: "open", Episode: "episode", NextProbeAt: tc.NextAttemptAt}
	if ok, err := DeferTurn(ctx, s, DeferredTurn{Turn: tc, ControlAfter: &control}); err != nil || !ok {
		t.Fatalf("defer: %v %v", ok, err)
	}
	if cursor, _ := chats.AgentCursor(s, msg.ChatJID); cursor != tc.InputLast {
		t.Fatalf("cursor %q", cursor)
	}
	saved, ok, err := ReadTurnContext(ctx, s, tc.TurnID)
	if err != nil || !ok || len(saved.InputKeys) != 1 || saved.InputKeys[0] != key || saved.ReturnTo != "web:return" {
		t.Fatalf("binding: %+v %v", saved, err)
	}
	messages, err := DeferredMessages(ctx, s, saved.InputKeys)
	if err != nil || len(messages) != 1 || messages[0].Content != "input" {
		t.Fatalf("messages: %+v %v", messages, err)
	}
	if ok, err := ClaimDeferredTurn(ctx, s, saved, "new", now); err != nil || ok {
		t.Fatalf("early claim: %v %v", ok, err)
	}
	if ok, err := ClaimDeferredTurn(ctx, s, saved, "new", tc.NextAttemptAt); err != nil || !ok {
		t.Fatalf("due claim: %v %v", ok, err)
	}
	if ok, err := ClaimDeferredTurn(ctx, s, saved, "other", tc.NextAttemptAt); err != nil || ok {
		t.Fatalf("duplicate claim: %v %v", ok, err)
	}
	got, exists, err := ReadTurnControl(ctx, s)
	if err != nil || !exists || got.Episode != control.Episode {
		t.Fatalf("control: %+v %v", got, err)
	}
	if ok, err := WriteTurnControl(ctx, s, nil, control); err != nil || ok {
		t.Fatalf("duplicate control: %v %v", ok, err)
	}
}

func TestSavePendingTurnGuards(t *testing.T) {
	ctx := t.Context()
	s := openTurnEntities(t)
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	msg, err := messages.AppendMessage(s, core.Message{ID: "input", ChatJID: "web:pending", Timestamp: now})
	if err != nil {
		t.Fatal(err)
	}
	key, err := messages.MessageKeyOf(msg)
	if err != nil {
		t.Fatal(err)
	}
	tc := TurnContext{TurnID: "pending", Folder: "demo", ChatJID: msg.ChatJID,
		InputLast: messages.MessageCursor(msg), InputKeys: []objstore.Key{key}, NextAttemptAt: now,
		RetryCount: 3, FailureCause: "ignored", ReturnTo: "web:return"}
	wrong := schema.MsgStamp(core.TS(now), "wrong")
	if ok, err := SavePendingTurn(ctx, s, tc, wrong); err != nil || ok {
		t.Fatalf("cursor guard: %v %v", ok, err)
	}
	if _, exists := TurnContextOf(s, tc.TurnID); exists {
		t.Fatal("partial save")
	}
	if err := groups.DeleteGroupRow(s, "demo"); err != nil {
		t.Fatal(err)
	}
	if ok, err := SavePendingTurn(ctx, s, tc, ""); err != nil || ok {
		t.Fatalf("group guard: %v %v", ok, err)
	}
	if err := groups.PutGroupRow(s, core.Group{Folder: "demo"}); err != nil {
		t.Fatal(err)
	}
	prior := schema.MsgStamp(core.TS(now.Add(time.Minute)), "later")
	if err := chats.SetAgentCursor(s, msg.ChatJID, prior); err != nil {
		t.Fatal(err)
	}
	if ok, err := SavePendingTurn(ctx, s, tc, prior); err != nil || !ok {
		t.Fatalf("save: %v %v", ok, err)
	}
	saved, exists := TurnContextOf(s, tc.TurnID)
	if !exists || saved.State != schema.TurnPendingRetry || saved.AttemptID == "" || saved.RetryCount != 0 ||
		saved.FailureCause != "" || saved.ReturnTo != tc.ReturnTo || saved.PriorCursor != prior || len(saved.InputKeys) != 1 || saved.InputKeys[0] != key || !saved.NextAttemptAt.Equal(now) {
		t.Fatalf("binding: %+v", saved)
	}
	if cursor, _ := chats.AgentCursor(s, msg.ChatJID); cursor != prior {
		t.Fatalf("cursor rewound: %q", cursor)
	}
	if ok, err := SavePendingTurn(ctx, s, tc, prior); err != nil || ok {
		t.Fatalf("duplicate save: %v %v", ok, err)
	}
}

func TestControlledProviderFailureGuards(t *testing.T) {
	ctx := t.Context()
	s := openTurnEntities(t)
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	if ok, err := OpenTurnContext(s, "provider", "demo", "", "web:provider", "u", "", nil); err != nil || !ok {
		t.Fatalf("open: %v %v", ok, err)
	}
	tc, _ := TurnContextOf(s, "provider")
	tc.ProviderFailureKind = "transient"
	tc.NextAttemptAt = now.Add(4 * time.Hour)
	before := TurnControlState{Phase: "closed", Episode: "one"}
	if ok, err := WriteTurnControl(ctx, s, nil, before); err != nil || !ok {
		t.Fatalf("control: %v %v", ok, err)
	}
	after := TurnControlState{Phase: "open", Episode: "two", Reason: "outage", NextProbeAt: now}
	stale := before
	stale.Episode = "stale"
	if ok, err := RecordControlledProviderFailure(ctx, s, tc, &stale, &after); err != nil || ok {
		t.Fatalf("singleton guard: %v %v", ok, err)
	}
	current, _ := TurnContextOf(s, tc.TurnID)
	if control, _, err := ReadTurnControl(ctx, s); err != nil || control != before || current.ProviderFailureAttempt != "" {
		t.Fatalf("partial refusal: %+v %+v %v", current, control, err)
	}
	wrong := tc
	wrong.AttemptID = "stale"
	if ok, err := RecordControlledProviderFailure(ctx, s, wrong, &before, &after); err != nil || ok {
		t.Fatalf("attempt guard: %v %v", ok, err)
	}
	if err := SetTurnState(s, tc.TurnID, schema.TurnPendingRetry); err != nil {
		t.Fatal(err)
	}
	if ok, err := RecordControlledProviderFailure(ctx, s, tc, &before, &after); err != nil || ok {
		t.Fatalf("state guard: %v %v", ok, err)
	}
	if err := SetTurnState(s, tc.TurnID, schema.TurnRunning); err != nil {
		t.Fatal(err)
	}
	if err := groups.DeleteGroupRow(s, tc.Folder); err != nil {
		t.Fatal(err)
	}
	if ok, err := RecordControlledProviderFailure(ctx, s, tc, &before, &after); err != nil || ok {
		t.Fatalf("group guard: %v %v", ok, err)
	}
	if err := groups.PutGroupRow(s, core.Group{Folder: tc.Folder}); err != nil {
		t.Fatal(err)
	}
	if ok, err := RecordControlledProviderFailure(ctx, s, tc, &before, &after); err != nil || !ok {
		t.Fatalf("record: %v %v", ok, err)
	}
	current, _ = TurnContextOf(s, tc.TurnID)
	control, exists, err := ReadTurnControl(ctx, s)
	if err != nil || !exists || control != after || current.State != schema.TurnRunning || current.ProviderFailureAttempt != tc.AttemptID || current.ProviderFailureKind != "transient" || !current.NextAttemptAt.Equal(tc.NextAttemptAt) {
		t.Fatalf("refusal: %+v %+v %v", current, control, err)
	}
	if ok, err := RecordControlledProviderFailure(ctx, s, tc, &after, &after); err != nil || ok {
		t.Fatalf("duplicate guard: %v %v", ok, err)
	}
}

func TestControlledFinishGuards(t *testing.T) {
	ctx := t.Context()
	s := openTurnEntities(t)
	if ok, err := OpenTurnContext(s, "finish", "demo", "", "web:finish", "u", "", nil); err != nil || !ok {
		t.Fatalf("open: %v %v", ok, err)
	}
	tc, _ := TurnContextOf(s, "finish")
	before := TurnControlState{Phase: "probe", Episode: "one", ProbeTurnID: tc.TurnID, ProbeAttemptID: tc.AttemptID}
	if ok, err := WriteTurnControl(ctx, s, nil, before); err != nil || !ok {
		t.Fatalf("control: %v %v", ok, err)
	}
	after := TurnControlState{Phase: "closed", Episode: "one"}
	stale := before
	stale.Episode = "stale"
	if ok, err := FinishControlledTurn(ctx, s, tc, &stale, &after); err != nil || ok {
		t.Fatalf("singleton guard: %v %v", ok, err)
	}
	current, _ := TurnContextOf(s, tc.TurnID)
	if current.State != schema.TurnRunning {
		t.Fatalf("partial finish: %+v", current)
	}
	wrong := tc
	wrong.AttemptID = "stale"
	if ok, err := FinishControlledTurn(ctx, s, wrong, &before, &after); err != nil || ok {
		t.Fatalf("attempt guard: %v %v", ok, err)
	}
	wrong = tc
	wrong.State = schema.TurnPendingRetry
	if ok, err := FinishControlledTurn(ctx, s, wrong, &before, &after); err != nil || ok {
		t.Fatalf("state guard: %v %v", ok, err)
	}
	if err := groups.DeleteGroupRow(s, tc.Folder); err != nil {
		t.Fatal(err)
	}
	if ok, err := FinishControlledTurn(ctx, s, tc, &before, &after); err != nil || ok {
		t.Fatalf("group guard: %v %v", ok, err)
	}
	if err := groups.PutGroupRow(s, core.Group{Folder: tc.Folder}); err != nil {
		t.Fatal(err)
	}
	if ok, err := FinishControlledTurn(ctx, s, tc, &before, &after); err != nil || !ok {
		t.Fatalf("finish: %v %v", ok, err)
	}
	current, _ = TurnContextOf(s, tc.TurnID)
	control, exists, err := ReadTurnControl(ctx, s)
	if current.State != schema.TurnDone || !current.RunReturned || err != nil || !exists || control.Phase != "closed" {
		t.Fatalf("finished: %+v %+v %v", current, control, err)
	}
	if ok, err := FinishControlledTurn(ctx, s, tc, &after, nil); err != nil || ok {
		t.Fatalf("duplicate finish: %v %v", ok, err)
	}
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	msg, err := messages.AppendMessage(s, core.Message{ID: "input", ChatJID: "web:cancel", Timestamp: now})
	if err != nil {
		t.Fatal(err)
	}
	key, err := messages.MessageKeyOf(msg)
	if err != nil {
		t.Fatal(err)
	}
	pending := TurnContext{TurnID: "cancel", Folder: "demo", ChatJID: msg.ChatJID,
		InputLast: messages.MessageCursor(msg), InputKeys: []objstore.Key{key}, NextAttemptAt: now}
	if ok, err := SavePendingTurn(ctx, s, pending, ""); err != nil || !ok {
		t.Fatalf("save: %v %v", ok, err)
	}
	pending, _ = TurnContextOf(s, pending.TurnID)
	if ok, err := FinishControlledTurn(ctx, s, pending, &after, nil); err != nil || !ok {
		t.Fatalf("cancel: %v %v", ok, err)
	}
	cancelled, _ := TurnContextOf(s, pending.TurnID)
	if cancelled.State != schema.TurnDone || !cancelled.RunReturned || !cancelled.NextAttemptAt.IsZero() {
		t.Fatalf("cancelled: %+v", cancelled)
	}
	if ok, err := OpenTurnContext(s, "submitted", "demo", "", "web:submitted", "u", "", nil); err != nil || !ok {
		t.Fatalf("open submitted: %v %v", ok, err)
	}
	if err := SetTurnState(s, "submitted", schema.TurnDone); err != nil {
		t.Fatal(err)
	}
	submitted, _ := TurnContextOf(s, "submitted")
	if ok, err := FinishControlledTurn(ctx, s, submitted, &after, nil); err != nil || !ok {
		t.Fatalf("close submitted execution: %v %v", ok, err)
	}
	if ok, err := FinishControlledTurn(ctx, s, submitted, &after, nil); err != nil || ok {
		t.Fatalf("closed execution accepted duplicate finish: %v %v", ok, err)
	}
}

func TestDeferredTurnCursorNeverRewinds(t *testing.T) {
	ctx := t.Context()
	s := openTurnEntities(t)
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	msg, err := messages.AppendMessage(s, core.Message{ID: "input", ChatJID: "web:cursor", Timestamp: now})
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := OpenTurnContext(s, "cursor", "demo", "", msg.ChatJID, "u", "", nil); err != nil || !ok {
		t.Fatalf("open: %v %v", ok, err)
	}
	tc, _ := TurnContextOf(s, "cursor")
	tc.InputLast, tc.NextAttemptAt = messages.MessageCursor(msg), now.Add(time.Hour)
	prior := schema.MsgStamp(core.TS(now.Add(time.Minute)), "later")
	if err := chats.SetAgentCursor(s, msg.ChatJID, prior); err != nil {
		t.Fatal(err)
	}
	if ok, err := DeferTurn(ctx, s, DeferredTurn{Turn: tc, PriorCursor: prior}); err != nil || !ok {
		t.Fatalf("defer: %v %v", ok, err)
	}
	if cursor, _ := chats.AgentCursor(s, msg.ChatJID); cursor != prior {
		t.Fatalf("cursor rewound: got %q want %q", cursor, prior)
	}
}

func TestControlledAdmissionGuards(t *testing.T) {
	ctx := t.Context()
	s := openTurnEntities(t)
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	if _, err := messages.AppendMessage(s, core.Message{ID: "last", ChatJID: "web:admit", Timestamp: now}); err != nil {
		t.Fatal(err)
	}
	before := TurnControlState{Phase: "open", Episode: "one", NextProbeAt: now}
	if ok, err := WriteTurnControl(ctx, s, nil, before); err != nil || !ok {
		t.Fatalf("control: %v %v", ok, err)
	}
	stale := before
	stale.Episode = "stale"
	after := TurnControlState{Phase: "probe", Episode: "one", ProbeTurnID: "admit", ProbeAttemptID: "attempt"}
	admission := &TurnAdmission{Controlled: true, AttemptID: "attempt", InputLast: schema.MsgStamp(core.TS(now), "last"),
		InputKeys:   []objstore.Key{{Partition: "input", Sort: "one"}},
		AmbientKeys: []objstore.Key{{Partition: "ambient", Sort: "one"}}, ControlBefore: &stale, ControlAfter: &after}
	if ok, _ := OpenTurnContext(s, "admit", "demo", "", "web:admit", "u", "", admission); ok {
		t.Fatal("stale singleton admitted")
	}
	admission.ControlBefore = &before
	if ok, err := OpenTurnContext(s, "admit", "demo", "", "web:admit", "u", "", admission); err != nil || !ok {
		t.Fatalf("admit: %v %v", ok, err)
	}
	tc, ok := TurnContextOf(s, "admit")
	if !ok || len(tc.InputKeys) != 1 || tc.InputKeys[0] != admission.InputKeys[0] || len(tc.AmbientKeys) != 1 || tc.AmbientKeys[0] != admission.AmbientKeys[0] {
		t.Fatalf("binding: %+v", tc)
	}
	got, exists, err := ReadTurnControl(ctx, s)
	if err != nil || !exists || got.Phase != "probe" || got.ProbeAttemptID != "attempt" {
		t.Fatalf("probe: %+v %v", got, err)
	}
	tc.NextAttemptAt = now.Add(time.Hour)
	if ok, err := DeferTurn(ctx, s, DeferredTurn{Turn: tc}); err != nil || !ok {
		t.Fatalf("defer: %v %v", ok, err)
	}
	saved, _ := TurnContextOf(s, tc.TurnID)
	if ok, err := ClaimControlledTurn(ctx, s, saved, &TurnAdmission{AttemptID: "next", ControlBefore: &stale}, tc.NextAttemptAt); err != nil || ok {
		t.Fatalf("stale control claim: %v %v", ok, err)
	}
	if ok, err := ClaimControlledTurn(ctx, s, saved, &TurnAdmission{AttemptID: "next", ControlBefore: &after}, now); err != nil || ok {
		t.Fatalf("early claim: %v %v", ok, err)
	}
	if ok, err := ClaimControlledTurn(ctx, s, saved, &TurnAdmission{AttemptID: "next", ControlBefore: &after}, tc.NextAttemptAt); err != nil || !ok {
		t.Fatalf("claim: %v %v", ok, err)
	}
}

func TestDeferredTurnSavedInputsAndAtomicRefusal(t *testing.T) {
	ctx := t.Context()
	cfg := dyntest.Config(t)
	cfg.Prefix = dynstore.TestPrefix()
	handle, err := dynstore.Dial(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, owner := range []string{schema.OwnerRoutd, schema.OwnerOnbod} {
		if err := store.PrepareOwner(ctx, handle, owner); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		entities, err := handle.Entities(context.Background())
		if err != nil {
			t.Error(err)
			return
		}
		for _, entity := range entities {
			if err := handle.DropEntity(context.Background(), entity); err != nil {
				t.Error(err)
			}
		}
	})
	s := store.NewOver(handle)
	if err := groups.PutGroupRow(s, core.Group{Folder: "demo"}); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	routeID, err := routes.AddRoute(s, core.Route{Match: "chat_jid=telegram:save", Target: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	input, err := messages.AppendMessage(s, core.Message{ID: "input", ChatJID: "telegram:save", Timestamp: now, Content: "original", Attachments: `[{"url":"original"}]`})
	if err != nil {
		t.Fatal(err)
	}
	ambient, err := messages.AppendMessage(s, core.Message{ID: "ambient", ChatJID: "web:save", Timestamp: now.Add(-time.Minute), Content: "context"})
	if err != nil {
		t.Fatal(err)
	}
	inputKey, _ := messages.MessageKeyOf(input)
	ambientKey, _ := messages.MessageKeyOf(ambient)
	if ok, err := OpenTurnContext(s, "saved", "demo", "topic", input.ChatJID, "sender", "web:return", nil); err != nil || !ok {
		t.Fatalf("open: %v %v", ok, err)
	}
	tc, _ := TurnContextOf(s, "saved")
	tc.InputLast, tc.NextAttemptAt = messages.MessageCursor(input), now.Add(time.Hour)
	tc.InputKeys, tc.AmbientKeys = []objstore.Key{inputKey}, []objstore.Key{ambientKey}
	control := TurnControlState{Phase: "open", Episode: "one"}
	if ok, err := WriteTurnControl(ctx, s, nil, control); err != nil || !ok {
		t.Fatalf("control: %v %v", ok, err)
	}
	stale := TurnControlState{Phase: "open", Episode: "stale"}
	if ok, err := DeferTurn(ctx, s, DeferredTurn{Turn: tc, ControlBefore: &stale, ControlAfter: &control}); err != nil || ok {
		t.Fatalf("stale control: %v %v", ok, err)
	}
	current, _ := TurnContextOf(s, tc.TurnID)
	cursor, _ := chats.AgentCursor(s, input.ChatJID)
	if current.State != schema.TurnRunning || cursor != "" {
		t.Fatalf("partial deferral: %+v cursor=%q", current, cursor)
	}
	if ok, err := DeferTurn(ctx, s, DeferredTurn{Turn: tc, ControlBefore: &control, ControlAfter: &control}); err != nil || !ok {
		t.Fatalf("defer: %v %v", ok, err)
	}
	if _, err := SweepExpiredRunning(s, 0); err != nil {
		t.Fatal(err)
	}
	if ok, err := OpenTurnContext(s, tc.TurnID, "demo", "changed", input.ChatJID, "other", "web:other", nil); (err != nil && !errors.Is(err, ErrTurnDeferred)) || ok {
		t.Fatalf("reopen deferred: %v %v", ok, err)
	}
	if _, err := routes.UpdateRoute(s, routeID, core.Route{Match: "chat_jid=telegram:save", Target: "other"}, ""); err != nil {
		t.Fatal(err)
	}
	if err := chats.BumpEngagement(s, input.ChatJID, "topic", "demo", now); err != nil {
		t.Fatal(err)
	}
	reopenedHandle, err := dynstore.Dial(cfg)
	if err != nil {
		t.Fatal(err)
	}
	reopened := store.NewOver(reopenedHandle)
	saved, ok, err := ReadTurnContext(ctx, reopened, tc.TurnID)
	if err != nil || !ok || saved.State != schema.TurnPendingRetry || saved.Topic != "topic" || saved.Trigger != "sender" || saved.ReturnTo != "web:return" {
		t.Fatalf("binding: %+v %v", saved, err)
	}
	inputs, err := DeferredMessages(ctx, reopened, saved.InputKeys)
	if err != nil || len(inputs) != 1 || inputs[0].Content != input.Content || inputs[0].Attachments != input.Attachments {
		t.Fatalf("input: %+v %v", inputs, err)
	}
	contextMessages, err := DeferredMessages(ctx, reopened, saved.AmbientKeys)
	if err != nil || len(contextMessages) != 1 || contextMessages[0].Content != ambient.Content {
		t.Fatalf("ambient: %+v %v", contextMessages, err)
	}
	if _, err := DeferredMessages(ctx, reopened, []objstore.Key{{Partition: "missing", Sort: "missing"}}); err == nil {
		t.Fatal("missing input accepted")
	}
}

func TestDeferredTurnRejectsChangedCursorAndMissingGroup(t *testing.T) {
	ctx := t.Context()
	s := openTurnEntities(t)
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	msg, err := messages.AppendMessage(s, core.Message{ID: "input", ChatJID: "web:guards", Timestamp: now})
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := OpenTurnContext(s, "guards", "demo", "", msg.ChatJID, "u", "", nil); err != nil || !ok {
		t.Fatalf("open: %v %v", ok, err)
	}
	tc, _ := TurnContextOf(s, "guards")
	tc.InputLast, tc.NextAttemptAt = messages.MessageCursor(msg), now.Add(time.Hour)
	if ok, err := DeferTurn(ctx, s, DeferredTurn{Turn: tc, PriorCursor: schema.MsgStamp(core.TS(now), "wrong")}); err != nil || ok {
		t.Fatalf("cursor guard: %v %v", ok, err)
	}
	if err := groups.DeleteGroupRow(s, "demo"); err != nil {
		t.Fatal(err)
	}
	if ok, err := DeferTurn(ctx, s, DeferredTurn{Turn: tc}); err != nil || ok {
		t.Fatalf("group guard: %v %v", ok, err)
	}
	current, _ := TurnContextOf(s, tc.TurnID)
	cursor, _ := chats.AgentCursor(s, msg.ChatJID)
	if current.State != schema.TurnRunning || cursor != "" {
		t.Fatalf("partial write: %+v cursor=%q", current, cursor)
	}
	if err := groups.PutGroupRow(s, core.Group{Folder: "demo"}); err != nil {
		t.Fatal(err)
	}
	if ok, err := DeferTurn(ctx, s, DeferredTurn{Turn: tc}); err != nil || !ok {
		t.Fatalf("defer: %v %v", ok, err)
	}
	saved, _ := TurnContextOf(s, tc.TurnID)
	stale := saved
	stale.AttemptID = "stale"
	if ok, err := ClaimDeferredTurn(ctx, s, stale, "new", tc.NextAttemptAt); err != nil || ok {
		t.Fatalf("claim attempt guard: %v %v", ok, err)
	}
	if err := groups.DeleteGroupRow(s, "demo"); err != nil {
		t.Fatal(err)
	}
	if ok, err := ClaimDeferredTurn(ctx, s, saved, "new", tc.NextAttemptAt); err != nil || ok {
		t.Fatalf("claim group guard: %v %v", ok, err)
	}
}
