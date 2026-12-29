package routd

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	apiv1 "github.com/kronael/arizuko/routd/api/v1"
	"github.com/kronael/arizuko/routd/turn"
	runedv1 "github.com/kronael/arizuko/runed/api/v1"
	"github.com/kronael/arizuko/store/feeds"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/turns"
)

func providerDue(t *testing.T, l *Loop, id string) {
	t.Helper()
	tc, _ := turns.TurnContextOf(l.db.Store, id)
	l.q.SetClock(func() time.Time { return tc.NextAttemptAt })
	if err := l.replay(id); err != nil {
		t.Fatal(err)
	}
}

func modelPauseDue(t *testing.T, l *Loop) {
	t.Helper()
	control, _, err := turns.ReadTurnControl(t.Context(), l.db.Store)
	if err != nil {
		t.Fatal(err)
	}
	l.q.SetClock(func() time.Time { return control.NextProbeAt })
}

func TestTurnControlProviderFailureFacts(t *testing.T) {
	db, l, p, _ := pauseFixture(t)
	now := time.Date(2026, 11, 14, 12, 0, 0, 0, time.UTC)
	l.q.SetClock(func() time.Time { return now })
	pauseInput(t, db, "web:a", "refused", "u", "saved", now)
	msg, _ := messages.MessageByID(db.Store, "web:a", "refused")
	keys, err := turn.MessageKeys([]core.Message{msg})
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := turns.OpenTurnContext(db.Store, "refused", "a", "", "web:a", "u", "", &turns.TurnAdmission{AttemptID: "attempt", InputLast: messages.MessageCursor(msg), InputKeys: keys}); err != nil || !ok {
		t.Fatalf("open attempt: %v %v", ok, err)
	}
	reset := now.Add(4 * time.Hour)
	req := apiv1.TurnResult{Status: "error", ProviderFailure: &apiv1.ProviderFailure{
		Reason: "authentication", ResetAt: core.TS(reset)}}
	if _, err := p.srv.recordTurnResultAttempt("refused", "attempt", req); err != nil {
		t.Fatal(err)
	}
	tc, ok := turns.TurnContextOf(db.Store, "refused")
	if !ok || tc.RetryCount != 0 || tc.ProviderFailureKind != "permanent" || !tc.NextAttemptAt.IsZero() {
		t.Fatalf("callback charged a retry: %+v", tc)
	}
	deferred, err := l.q.Complete(tc, runedv1.RunOutcome{Outcome: runedv1.OutcomeError}, nil, turn.Work{})
	if err != nil || deferred {
		t.Fatalf("authentication retried: deferred=%v err=%v", deferred, err)
	}
	tc, ok = turns.TurnContextOf(db.Store, "refused")
	if !ok || tc.State != schema.TurnDone || tc.RetryCount != 0 {
		t.Fatalf("completed refusal: %+v", tc)
	}
	due, err := turns.DeferredTurns(t.Context(), db.Store, reset.Add(time.Hour))
	if err != nil || len(due) != 0 {
		t.Fatalf("terminal retry work: %+v err=%v", due, err)
	}
	control, _, err := turns.ReadTurnControl(t.Context(), db.Store)
	if err != nil || control.Phase != "open" || !control.NextProbeAt.Equal(now.Add(time.Hour)) {
		t.Fatalf("terminal cooldown: %+v err=%v", control, err)
	}
}

func TestTurnControlProviderInstancePause(t *testing.T) {
	db, l, p, _ := pauseFixture(t)
	now := time.Now().UTC()
	l.q.SetClock(func() time.Time { return now })
	pauseInput(t, db, "web:a", "refused", "u", "saved", now)
	msg, _ := messages.MessageByID(db.Store, "web:a", "refused")
	keys, _ := turn.MessageKeys([]core.Message{msg})
	_, err := turns.OpenTurnContext(db.Store, "refused", "a", "", "web:a", "u", "", &turns.TurnAdmission{AttemptID: "attempt", InputLast: messages.MessageCursor(msg), InputKeys: keys})
	if err != nil {
		t.Fatal(err)
	}
	req := apiv1.TurnResult{Status: "error", ProviderFailure: &apiv1.ProviderFailure{Reason: "outage"}}
	if _, err := p.srv.recordTurnResultAttempt("refused", "attempt", req); err != nil {
		t.Fatal(err)
	}
	pauseInput(t, db, "web:b", "other", "u", "other folder", now)
	processPauseChat(t, l, "web:b")
	if len(p.runs) != 0 {
		t.Fatal("provider callback did not immediately block the instance")
	}
	tc, _ := turns.TurnContextOf(db.Store, "refused")
	if tc.State != schema.TurnRunning || tc.RunReturned || tc.ProviderFailureKind != "transient" || !tc.NextAttemptAt.IsZero() {
		t.Fatalf("callback released execution or invented a reset: %+v", tc)
	}
	control, _, _ := turns.ReadTurnControl(t.Context(), db.Store)
	if control.Folder != "" || !control.NextProbeAt.Equal(now.Add(30*time.Second)) {
		t.Fatalf("a refusal with no reset did not hold every folder: %+v", control)
	}
	for _, frame := range []apiv1.TurnResult{req, {Status: "success"}} {
		if _, err := p.srv.recordTurnResultAttempt("refused", "attempt", frame); err == nil {
			t.Fatal("refused attempt accepted a later callback")
		}
	}
	after, _, _ := turns.ReadTurnControl(t.Context(), db.Store)
	if after != control || !turn.CallbackClosed(tc) {
		t.Fatal("duplicate refusal changed episode or callback marker stayed open")
	}
	fns := p.srv.buildRoutdFns(turnMCP{folder: "a", turnID: tc.TurnID, attempt: tc.AttemptID})
	if _, err := fns.CheckTurn("a", tc.TurnID); err == nil {
		t.Fatal("refused attempt accepted a delivery check")
	}
	if _, err := turns.OpenTurnContext(db.Store, "later-refusal", "a", "", "web:a", "u", "", nil); err != nil {
		t.Fatal(err)
	}
	later, _ := turns.TurnContextOf(db.Store, "later-refusal")
	if _, err := l.q.Refuse(later, "authentication", time.Time{}); err != nil {
		t.Fatal(err)
	}
	if control, _, err := turns.ReadTurnControl(t.Context(), db.Store); err != nil || control.Reason != "authentication" {
		t.Fatalf("later refusal reason: %+v %v", control, err)
	}
	now = now.Add(4 * time.Hour)
	processPauseChat(t, l, "web:b")
	if len(p.runs) != 0 {
		t.Fatal("provider callback admitted another run before runtime return")
	}
	deferred, err := l.q.Complete(tc, runedv1.RunOutcome{Outcome: runedv1.OutcomeError}, nil, turn.Work{})
	if err != nil || !deferred {
		t.Fatalf("provider refusal failed to retry: %v %v", deferred, err)
	}
	tc, _ = turns.TurnContextOf(db.Store, "refused")
	if tc.State != schema.TurnPendingRetry || tc.RetryCount != 1 || !tc.NextAttemptAt.Equal(now.Add(30*time.Second)) || db.GetAgentCursor("web:a") != tc.InputLast {
		t.Fatalf("provider deferral: %+v", tc)
	}
	providerDue(t, l, "refused")
	after, _, _ = turns.ReadTurnControl(t.Context(), db.Store)
	if after.Phase != "closed" || len(p.runs) != 1 {
		t.Fatalf("runtime recovery: %+v runs=%d", after, len(p.runs))
	}
}

// Folder a's model reaches its spend cap, and the provider names a reset 72
// hours away. The breaker holds folder a until that reset and folder b runs.
// Folder a's next message waits until the reset or the operator's retry.
func TestProviderResetHoldsItsFolder(t *testing.T) {
	for _, release := range []string{"reset", "operator retry"} {
		t.Run(release, func(t *testing.T) {
			db, l, p, _ := pauseFixture(t, "spend_limit")
			now := time.Now().UTC()
			l.q.SetClock(func() time.Time { return now })
			reset := now.Add(72 * time.Hour)
			p.resetAt = core.TS(reset)
			pauseInput(t, db, "web:a", "capped", "u", "first", now)
			processPauseChat(t, l, "web:a")
			tc, _ := turns.TurnContextOf(db.Store, "capped")
			control, _, _ := turns.ReadTurnControl(t.Context(), db.Store)
			if tc.State != schema.TurnPendingRetry || !tc.NextAttemptAt.Equal(reset) ||
				control.Phase != "open" || control.Folder != "a" || control.Reason != "spend_limit" || !control.NextProbeAt.Equal(reset) {
				t.Fatalf("hold after the refusal: turn=%+v control=%+v", tc, control)
			}
			notice := "Model unavailable. Retry scheduled. Retry 1 at " + reset.Format(time.DateTime) + " UTC."
			if row, ok := messages.LastStatusRow(db.Store, "web:a", "capped"); !ok || row.Content != notice {
				t.Fatalf("notice = %q, want %q", row.Content, notice)
			}
			pauseInput(t, db, "web:b", "other", "v", "other folder", now)
			processPauseChat(t, l, "web:b")
			if after, _, _ := turns.ReadTurnControl(t.Context(), db.Store); len(p.runs) != 2 || p.runs[1].TurnID != "other" || after != control {
				t.Fatalf("folder b did not run beside the hold: runs=%d control=%+v", len(p.runs), after)
			}
			pauseInput(t, db, "web:a", "next", "u", "second", now.Add(time.Second))
			processPauseChat(t, l, "web:a")
			if err := l.replay("capped"); err != nil {
				t.Fatal(err)
			}
			if len(p.runs) != 2 {
				t.Fatalf("folder a ran before its reset: %+v", p.runs)
			}
			if release == "reset" {
				now = reset
			} else if w := doJSON(t, p.srv.Handler(), "POST", "/v1/turn_control/retry", "", map[string]string{"turn_id": "capped"}); w.Code != 200 {
				t.Fatalf("retry=%d %s", w.Code, w.Body.String())
			}
			if err := l.replay("capped"); err != nil {
				t.Fatal(err)
			}
			if err := l.replay("next"); err != nil {
				t.Fatal(err)
			}
			control, _, _ = turns.ReadTurnControl(t.Context(), db.Store)
			if len(p.runs) != 4 || p.runs[2].TurnID != "capped" || p.runs[3].TurnID != "next" || control.Phase != "closed" {
				t.Fatalf("folder a did not resume: runs=%+v control=%+v", p.runs, control)
			}
		})
	}
}

// Folder a waits on its spend cap for 72 hours. Folder b then meets an outage,
// which names no reset. The outage takes the breaker for every folder with its
// own short retry, and it does not inherit folder a's 72 hours.
func TestInstanceRefusalTakesTheBreakerFromAFolderHold(t *testing.T) {
	db, l, p, _ := pauseFixture(t, "spend_limit", "outage")
	now := time.Now().UTC()
	l.q.SetClock(func() time.Time { return now })
	p.resetAt = core.TS(now.Add(72 * time.Hour))
	pauseInput(t, db, "web:a", "capped", "u", "first", now)
	processPauseChat(t, l, "web:a")
	p.resetAt = ""
	pauseInput(t, db, "web:b", "down", "v", "second", now.Add(time.Second))
	processPauseChat(t, l, "web:b")
	control, _, _ := turns.ReadTurnControl(t.Context(), db.Store)
	if control.Phase != "open" || control.Folder != "" || control.Reason != "outage" ||
		control.ProbeTurnID != "down" || !control.NextProbeAt.Equal(now.Add(30*time.Second)) {
		t.Fatalf("the outage did not take the breaker: %+v", control)
	}
	now = now.Add(30 * time.Second)
	if err := l.replay("down"); err != nil {
		t.Fatal(err)
	}
	control, _, _ = turns.ReadTurnControl(t.Context(), db.Store)
	capped, _ := turns.TurnContextOf(db.Store, "capped")
	if len(p.runs) != 3 || p.runs[2].TurnID != "down" || control.Phase != "closed" || capped.State != schema.TurnPendingRetry {
		t.Fatalf("the outage probe did not recover: runs=%+v control=%+v capped=%+v", p.runs, control, capped)
	}
}

func TestTurnControlProviderExhaustion(t *testing.T) {
	for _, scheduled := range []bool{false, true} {
		t.Run(fmt.Sprint(scheduled), func(t *testing.T) {
			db, l, p, _ := pauseFixture(t, "outage", "outage", "outage", "outage", "outage", "outage", "outage", "outage", "outage", "outage")

			now := time.Now().UTC()
			l.q.SetClock(func() time.Time { return now })
			sender := "u"
			if scheduled {
				sender = "timed"
			}
			pauseInput(t, db, "web:a", "refused", sender, "saved", now)
			processPauseChat(t, l, "web:a")
			for count := 1; count <= 9; count++ {
				tc, _ := turns.TurnContextOf(db.Store, "refused")
				if tc.State != schema.TurnPendingRetry || tc.RetryCount != count || !tc.NextAttemptAt.Equal(now.Add(min(30*time.Second<<(count-1), time.Hour))) {
					t.Fatalf("retry %d not pending with shared delay: %+v", count, tc)
				}
				now = tc.NextAttemptAt
				providerDue(t, l, "refused")
			}
			tc, _ := turns.TurnContextOf(db.Store, "refused")
			control, _, _ := turns.ReadTurnControl(t.Context(), db.Store)
			if len(p.runs) != 10 || tc.State != schema.TurnDone || tc.RetryCount != 9 || control.Reason != "outage" || control.Phase != "open" || control.ProbeTurnID != "" || !control.NextProbeAt.Equal(now.Add(time.Hour)) {
				t.Fatalf("exhaustion: runs=%d turn=%+v control=%+v", len(p.runs), tc, control)
			}
			pauseInput(t, db, "web:b", "next", "v", "next", now)
			processPauseChat(t, l, "web:b")
			if len(p.runs) != 10 {
				t.Fatal("exhaustion bypassed hourly cooldown")
			}
			now = control.NextProbeAt
			l.q.SetClock(func() time.Time { return now })
			if err := l.replay("next"); err != nil {
				t.Fatal(err)
			}
			control, _, _ = turns.ReadTurnControl(t.Context(), db.Store)
			if len(p.runs) != 11 || control.Phase != "closed" {
				t.Fatalf("successor did not recover: %+v", control)
			}
		})
	}
}

func TestTurnControlProviderCallbackRestart(t *testing.T) {
	db, _, p, dl := pauseFixture(t)
	now := time.Now().UTC()
	pauseInput(t, db, "web:a", "refused", "u", "saved", now)
	msg, _ := messages.MessageByID(db.Store, "web:a", "refused")
	keys, _ := turn.MessageKeys([]core.Message{msg})
	_, err := turns.OpenTurnContext(db.Store, "refused", "a", "", "web:a", "u", "", &turns.TurnAdmission{AttemptID: "attempt", InputLast: messages.MessageCursor(msg), InputKeys: keys})
	if err != nil {
		t.Fatal(err)
	}
	_ = setRunID(db, "refused", "captured")
	_, err = p.srv.recordTurnResultAttempt("refused", "attempt", apiv1.TurnResult{Status: "error", ProviderFailure: &apiv1.ProviderFailure{Reason: "outage"}})
	if err != nil {
		t.Fatal(err)
	}
	restarted := NewLoop(db, p, LoopConfig{Channels: dl})
	t.Cleanup(restarted.StopQueue)
	p.srv = NewServer(db, restarted, dl, nil, 0, "")
	p.stopErr = errors.New("runed unavailable")
	if err := restarted.q.Recover(true); err == nil {
		t.Fatal("failed reconciliation released execution")
	}
	pauseInput(t, db, "web:b", "other", "u", "other", now)
	processPauseChat(t, restarted, "web:b")
	if len(p.runs) != 0 {
		t.Fatal("restart admitted before reconciliation")
	}
	p.stopErr = nil
	if err := restarted.q.Recover(false); err != nil {
		t.Fatal(err)
	}
	tc, _ := turns.TurnContextOf(db.Store, "refused")
	if tc.State != schema.TurnPendingRetry || tc.RetryCount != 1 || len(p.kills) != 2 {
		t.Fatalf("callback recovery: %+v kills=%v", tc, p.kills)
	}
	if err := restarted.q.Recover(false); err != nil {
		t.Fatal(err)
	}
	providerDue(t, restarted, "refused")
	if len(p.runs) != 1 {
		t.Fatal("recovery replayed more than once")
	}
}

func TestTurnControlProviderTransportFailure(t *testing.T) {
	db, l, p, _ := pauseFixture(t, "outage")
	p.runErr = &runedv1.APIError{Status: 502, Code: "gateway_error"}
	p.stopErr = errors.New("kill unconfirmed")
	pauseInput(t, db, "web:a", "refused", "u", "saved", time.Now())
	if err := l.processAndReplay("web:a"); !errors.Is(err, p.stopErr) {
		t.Fatalf("provider transport did not reconcile: %v", err)
	}
	tc, _ := turns.TurnContextOf(db.Store, "refused")
	if tc.State != schema.TurnRunning || tc.RetryCount != 0 || len(p.kills) != 1 {
		t.Fatalf("uncertain provider execution deferred: %+v kills=%v", tc, p.kills)
	}
	p.stopErr = nil
	if err := l.q.Recover(false); err != nil {
		t.Fatal(err)
	}
	tc, _ = turns.TurnContextOf(db.Store, "refused")
	if tc.State != schema.TurnPendingRetry || tc.RetryCount != 1 || len(p.kills) != 2 {
		t.Fatalf("confirmed provider execution not deferred: %+v", tc)
	}
}

func TestModelPauseFailureBeforeGuestSubmissionDoesNotProveRecovery(t *testing.T) {
	for _, sample := range []struct {
		name    string
		outcome runedv1.RunOutcome
	}{
		{"exhausted", runedv1.RunOutcome{Outcome: runedv1.OutcomeError}},
		{"terminal", runedv1.RunOutcome{Outcome: runedv1.OutcomeError, Terminal: true}},
		{"silent", runedv1.RunOutcome{Outcome: runedv1.OutcomeOK}},
	} {
		t.Run(sample.name, func(t *testing.T) {
			db, l, p, _ := pauseFixture(t, "outage")

			pauseInput(t, db, "web:a", "refused", "u", "saved", time.Now())
			processPauseChat(t, l, "web:a")
			p.noSubmission, p.localOutcome = true, sample.outcome
			for count := 1; count <= 9; count++ {
				providerDue(t, l, "refused")
				tc, _ := turns.TurnContextOf(db.Store, "refused")
				if tc.State == schema.TurnDone {
					break
				}
				if tc.RetryCount != count+1 || tc.State != schema.TurnPendingRetry {
					t.Fatalf("retry %d not deferred: %+v", count, tc)
				}
			}
			tc, _ := turns.TurnContextOf(db.Store, "refused")
			control, _, _ := turns.ReadTurnControl(t.Context(), db.Store)
			if tc.State != schema.TurnDone || control.Phase != "open" {
				t.Fatalf("failed probe proved recovery: turn=%+v control=%+v", tc, control)
			}
		})
	}
}

func TestTurnControlProviderSavedReplay(t *testing.T) {
	db, l, p, _ := pauseFixture(t, "rate_limit")
	jid := "telegram:group/saved"
	doSetRoutes(t, db, []core.Route{{Match: "chat_jid=" + jid, Target: "a"}})
	pauseInput(t, db, jid, "refused", "u", "saved", time.Now())
	processPauseChat(t, l, jid)
	doSetRoutes(t, db, []core.Route{{Match: "chat_jid=" + jid, Target: "b"}})
	pauseInput(t, db, jid, "later", "u", "later", time.Now().Add(time.Second))
	p.busy = true
	providerDue(t, l, "refused")
	waiting, ok := turns.TurnContextOf(db.Store, "refused")
	if !ok || waiting.State != schema.TurnPendingRetry || waiting.Folder != "a" || waiting.RetryCount != 2 {
		t.Fatalf("saved capacity binding changed: %+v", waiting)
	}
	p.busy = false
	providerDue(t, l, "refused")
	if len(p.runs) != 3 || p.runs[1].Folder != "a" || p.runs[2].Folder != "a" || strings.Contains(p.runs[2].MessageBatch, "later") {
		t.Fatalf("saved provider binding changed: %+v", p.runs)
	}
}

func TestTurnControlProviderDeadline(t *testing.T) {
	for _, sample := range []struct {
		name     string
		failure  error
		terminal bool
		result   bool
		reply    bool
	}{
		{name: "canceled", failure: context.Canceled},
		{name: "deadline", failure: context.DeadlineExceeded},
		{name: "terminal", terminal: true},
		{name: "result", result: true},
		{name: "reply", reply: true},
	} {
		t.Run(sample.name, func(t *testing.T) {
			db, l, p, _ := pauseFixture(t)
			pauseInput(t, db, "web:a", "refused", "u", "saved", time.Now())
			msg, _ := messages.MessageByID(db.Store, "web:a", "refused")
			keys, _ := turn.MessageKeys([]core.Message{msg})
			_, _ = turns.OpenTurnContext(db.Store, "refused", "a", "", "web:a", "u", "", &turns.TurnAdmission{InputLast: messages.MessageCursor(msg), InputKeys: keys})
			tc, _ := turns.TurnContextOf(db.Store, "refused")
			_, err := p.srv.recordTurnResultAttempt(tc.TurnID, tc.AttemptID, apiv1.TurnResult{Status: "error", ProviderFailure: &apiv1.ProviderFailure{Reason: "outage"}})
			if err != nil {
				t.Fatal(err)
			}
			tc, _ = turns.TurnContextOf(db.Store, "refused")
			if sample.result {
				if _, err := turns.RecordTurnResult(db.Store, tc.Folder, tc.TurnID, "", "success", "", turns.TurnUsage{}); err != nil {
					t.Fatal(err)
				}
			}
			if sample.reply {
				p.srv.replyForTest(t, tc.TurnID, tc.ChatJID, "answered")
			}
			if deferred, err := l.q.Complete(tc, runedv1.RunOutcome{Terminal: sample.terminal}, sample.failure, turn.Work{}); err != nil || deferred {
				t.Fatalf("stop/deadline retried: %v %v", deferred, err)
			}
		})
	}
}

func TestTurnControlProviderEpisodeFence(t *testing.T) {
	db, l, _, _ := pauseFixture(t, "outage")
	_, _ = turns.OpenTurnContext(db.Store, "older", "b", "", "web:b", "u", "", nil)
	pauseInput(t, db, "web:a", "refused", "u", "saved", time.Now())
	processPauseChat(t, l, "web:a")
	saved, _ := turns.TurnContextOf(db.Store, "refused")
	l.q.SetClock(func() time.Time { return saved.NextAttemptAt })
	admission := &turns.TurnAdmission{AttemptID: "probe"}
	work, ok, err := l.q.Admit(saved, admission, &saved)
	if err != nil || !ok {
		t.Fatalf("probe admission: %v %v", ok, err)
	}
	other, _ := turns.TurnContextOf(db.Store, "older")
	if _, err := l.q.Refuse(other, "outage", time.Time{}); err != nil {
		t.Fatal(err)
	}
	before, _, _ := turns.ReadTurnControl(t.Context(), db.Store)
	probe, _ := turns.TurnContextOf(db.Store, "refused")
	if _, err := turns.RecordTurnResult(db.Store, probe.Folder, probe.TurnID, "", "success", "", turns.TurnUsage{}); err != nil {
		t.Fatal(err)
	}
	if _, err := l.q.Complete(probe, runedv1.RunOutcome{Outcome: runedv1.OutcomeOK}, nil, work); err != nil {
		t.Fatal(err)
	}
	after, _, _ := turns.ReadTurnControl(t.Context(), db.Store)
	if after.Phase != before.Phase || after.Episode != before.Episode || after.NextProbeAt != before.NextProbeAt {
		t.Fatal("successful provider probe cleared a newer refusal episode")
	}
}

func TestTurnControlProviderEarlySubmission(t *testing.T) {
	db, l, p, _ := pauseFixture(t, "outage")
	pauseInput(t, db, "web:a", "refused", "u", "saved", time.Now())
	processPauseChat(t, l, "web:a")
	saved, _ := turns.TurnContextOf(db.Store, "refused")
	l.q.SetClock(func() time.Time { return saved.NextAttemptAt })
	work, ok, err := l.q.Admit(saved, &turns.TurnAdmission{AttemptID: "probe"}, &saved)
	if err != nil || !ok {
		t.Fatalf("probe admission: %v %v", ok, err)
	}
	p.srv.replyForTest(t, "refused", "web:a", "recovered")
	if _, err := p.srv.recordTurnResultAttempt("refused", "probe", apiv1.TurnResult{Status: "success"}); err != nil {
		t.Fatal(err)
	}
	control, _, _ := turns.ReadTurnControl(t.Context(), db.Store)
	if control.Phase != "probe" {
		t.Fatal("early submission proved provider recovery")
	}
	tc, _ := turns.TurnContextOf(db.Store, "refused")
	if _, err := l.q.Complete(tc, runedv1.RunOutcome{Outcome: runedv1.OutcomeOK}, nil, work); err != nil {
		t.Fatal(err)
	}
	control, _, _ = turns.ReadTurnControl(t.Context(), db.Store)
	if control.Phase != "closed" {
		t.Fatal("runtime confirmation did not clear the breaker")
	}
}

// The operator hears of a model limit once, when it starts holding turns, and
// again only after a turn has succeeded. A bare 429 and an outage say nothing.
func TestAModelLimitTellsTheOperatorOncePerEpisode(t *testing.T) {
	for _, c := range []struct {
		reason string
		reset  time.Duration
		want   int
	}{
		{"spend_limit", 0, 1},
		{"spend_limit", time.Hour, 1},
		{"rate_limit", time.Hour, 1},
		{"rate_limit", 0, 0},
		{"outage", 0, 0},
	} {
		t.Run(fmt.Sprint(c.reason, c.reset), func(t *testing.T) {
			db, l, p, _ := pauseFixture(t)
			doSetRoutes(t, db, []core.Route{{Match: "chat_jid=telegram:me", Target: "a?issues"}})
			now := time.Now().UTC()
			refuse := func(turnID string) {
				t.Helper()
				if _, err := turns.OpenTurnContext(db.Store, turnID, "a", "", "web:a", "u", "", &turns.TurnAdmission{AttemptID: turnID}); err != nil {
					t.Fatal(err)
				}
				failure := &apiv1.ProviderFailure{Reason: c.reason}
				if c.reset > 0 {
					failure.ResetAt = core.TS(now.Add(c.reset))
				}
				if _, err := p.srv.recordTurnResultAttempt(turnID, turnID, apiv1.TurnResult{Status: "error", ProviderFailure: failure}); err != nil {
					t.Fatal(err)
				}
			}
			notices := func() int {
				t.Helper()
				rows, err := feeds.PendingOutbound(t.Context(), db.Store, time.Now().Add(time.Hour), 100)
				if err != nil {
					t.Fatal(err)
				}
				n := 0
				for _, row := range rows {
					if row.ChatJID == "telegram:me" && strings.Contains(row.Content, c.reason) {
						n++
					}
				}
				return n
			}
			refuse("first")
			refuse("second")
			if got := notices(); got != c.want {
				t.Fatalf("notices while the limit stands = %d, want %d", got, c.want)
			}
			control, _, err := turns.ReadTurnControl(t.Context(), l.db.Store)
			if err != nil {
				t.Fatal(err)
			}
			closed := turns.TurnControlState{Phase: "closed", Episode: control.Episode}
			if ok, err := turns.WriteTurnControl(t.Context(), l.db.Store, &control, closed); err != nil || !ok {
				t.Fatalf("close the breaker: ok=%v err=%v", ok, err)
			}
			refuse("third")
			if got := notices(); got != 2*c.want {
				t.Errorf("notices after a success and a new limit = %d, want %d", got, 2*c.want)
			}
		})
	}
}
