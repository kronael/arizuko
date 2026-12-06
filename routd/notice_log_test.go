package routd

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/kronael/arizuko/chanlib"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/routd/turn"
	runedv1 "github.com/kronael/arizuko/runed/api/v1"
	"github.com/kronael/arizuko/store/messages"
)

// noticeFailingChannel refuses every notice a turn owes and delivers the rest.
type noticeFailingChannel struct{ *recChannel }

func (d *noticeFailingChannel) Channel(_, _ string) (turn.Channel, bool) { return d, false }

func (d *noticeFailingChannel) SendOptionsCtx(ctx context.Context, jid, text string, options []chanlib.Option,
	replyTo, threadID, threadRoot, idem, title string) (string, error) {
	for _, prefix := range []string{"status-"} {
		if strings.HasPrefix(idem, prefix) {
			_, _ = d.recChannel.SendOptionsCtx(ctx, jid, text, options, replyTo, threadID, threadRoot, idem, title)
			return "", errSend
		}
	}
	return d.recChannel.SendOptionsCtx(ctx, jid, text, options, replyTo, threadID, threadRoot, idem, title)
}

func captureWarnings(t *testing.T) *syncBuf {
	t.Helper()
	buf := &syncBuf{}
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelWarn})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return buf
}

func assertNoticeLogged(t *testing.T, logs *syncBuf, jid string) {
	t.Helper()
	var line string
	for _, l := range strings.Split(logs.String(), "\n") {
		if strings.Contains(l, "status operation queued") {
			line = l
		}
	}
	if line == "" {
		t.Fatalf("no WARN for the failed notice send; log:\n%s", logs.String())
	}
	for _, want := range []string{"level=WARN", "jid=" + jid, "turn_id=", "err="} {
		if !strings.Contains(line, want) {
			t.Fatalf("notice WARN %q lacks %q", line, want)
		}
	}
	if strings.Contains(line, "turn_id= ") || strings.HasSuffix(line, "turn_id=") {
		t.Fatalf("notice WARN %q has an empty turn id", line)
	}
}

func TestNoticeSend_FailureIsLogged(t *testing.T) {
	t.Run("ghost group", func(t *testing.T) {
		logs := captureWarnings(t)
		db := memDB(t)
		dl := &noticeFailingChannel{&recChannel{}}
		loop := NewLoop(db, runnerFn(func(context.Context, runedv1.RunRequest) (runedv1.RunOutcome, error) {
			return runedv1.RunOutcome{Outcome: runedv1.OutcomeOK}, nil
		}), LoopConfig{Channels: dl})
		loop.StopQueue()
		doSetRoutes(t, db, []core.Route{{Match: "platform=slack", Target: "ghost"}})
		_ = db.PutMessage(core.Message{ID: "g1", ChatJID: "slack:T/C/U", Sender: "u1",
			Content: "hi", Timestamp: time.Now().UTC(), Verb: "message"})

		_ = loop.processGroupMessages("slack:T/C/U")

		if sent := dl.sentMsgs(); len(sent) != 1 || sent[0].text != turn.RenderStatus(turn.Status{Phase: "setup"}) {
			t.Fatalf("sends=%+v, want the ghost-group notice", sent)
		}
		assertNoticeLogged(t, logs, "slack:T/C/U")
	})

	for _, tc := range []struct{ mode, notice string }{
		{"silent", turn.RenderStatus(turn.Status{Phase: "silent"})},
		{"error", turn.RenderStatus(turn.Status{Phase: "final", Cause: "Agent could not complete the request"})},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			logs := captureWarnings(t)
			dl := &noticeFailingChannel{&recChannel{}}
			runner := &reportingRunner{mode: tc.mode}
			db, srv := newTypingRoutd(t, runner, dl)
			runner.srv = srv
			const jid = "slack:T/C/P1"
			seedTypingMsg(t, db, srv, jid)

			if err := srv.loop.processGroupMessages(jid); err != nil {
				t.Fatal(err)
			}
			var tried bool
			for _, m := range dl.sentMsgs() {
				tried = tried || m.text == tc.notice
			}
			row, ok := messages.LastStatusRow(db.Store, jid, "tm1")
			if !tried && (!ok || row.Content != tc.notice) {
				t.Fatalf("sends=%+v status=%+v, want the %s notice owed", dl.sentMsgs(), row, tc.mode)
			}
			assertNoticeLogged(t, logs, jid)
		})
	}
}
