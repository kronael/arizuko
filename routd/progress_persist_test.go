package routd

import (
	"context"
	"testing"
	"time"

	"github.com/kronael/arizuko/chanlib"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/routd/turn"
	"github.com/kronael/arizuko/store/feeds"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/turns"
)

type progressInspectChannel struct {
	*recChannel
	db  *DB
	row core.Message
}

type progressRetryChannel struct {
	*recChannel
	started chan struct{}
	release chan struct{}
}

func (d *progressRetryChannel) Channel(_, _ string) (turn.Channel, bool) { return d, false }

func (d *progressRetryChannel) SendOptionsCtx(ctx context.Context, jid, text string, options []chanlib.Option,
	replyTo, threadID, root, id, title string) (string, error) {
	select {
	case d.started <- struct{}{}:
	default:
	}
	<-d.release
	return d.recChannel.SendOptionsCtx(ctx, jid, text, options, replyTo, threadID, root, id, title)
}

func (d *progressInspectChannel) Channel(_, _ string) (turn.Channel, bool) { return d, false }

func (d *progressInspectChannel) SendOptionsCtx(ctx context.Context, jid, text string, options []chanlib.Option,
	replyTo, threadID, root, id, title string) (string, error) {
	d.row, _ = messages.MessageByID(d.db.Store, jid, id)
	return d.recChannel.SendOptionsCtx(ctx, jid, text, options, replyTo, threadID, root, id, title)
}

func TestProgress_FirstSendIsStoredAndMarkedDelivered(t *testing.T) {
	db, _ := newProgressTurn(t, &recChannel{}, "")
	if _, err := turns.OpenTurnContext(db.Store, "t1", "demo", "tt", progressJID, "u1", "", nil); err != nil {
		t.Fatal(err)
	}
	if err := messages.PutMessage(db.Store, core.Message{ID: "future", ChatJID: progressJID, Content: "future", Timestamp: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	dl := &progressInspectChannel{recChannel: &recChannel{}, db: db}
	srv := NewServer(db, nil, dl, nil, 0, "")
	if err := srv.mcpSubmitStatus("t1", "working"); err != nil {
		t.Fatal(err)
	}
	if dl.row.Verb != "status" || dl.row.TurnID != "t1" || dl.row.Topic != "tt" || dl.row.Content != "⏳ working" {
		t.Fatalf("row during send: %+v", dl.row)
	}
	row, ok := messages.MessageByID(db.Store, progressJID, dl.row.ID)
	if !ok || row.PlatformID == "" {
		t.Fatalf("delivered row: %+v", row)
	}
	pending, err := feeds.PendingOutbound(context.Background(), db.Store, time.Now().Add(2*time.Hour), 100)
	if err != nil || len(pending) != 0 {
		t.Fatalf("pending: %+v %v", pending, err)
	}
}

func TestProgress_RetryFinishesBeforeEnd(t *testing.T) {
	base := &recChannel{failSend: true}
	db, srv := newProgressTurn(t, base, "")
	if err := srv.mcpSubmitStatus("t1", "working"); err != nil {
		t.Fatal(err)
	}
	base.failSend = false
	dl := &progressRetryChannel{recChannel: base, started: make(chan struct{}, 2), release: make(chan struct{})}
	loop := NewLoop(db, &recRunner{}, LoopConfig{Channels: dl})
	done := make(chan struct{})
	go func() { loop.maybeRetryOutbound(time.Now().Add(time.Hour)); close(done) }()
	<-dl.started
	ended := make(chan struct{})
	go func() { srv.turnEngine().FinishTurn(dl, "t1", turn.EndDone); close(ended) }()
	select {
	case <-ended:
		close(dl.release)
		<-done
		t.Fatal("end passed retry")
	case <-time.After(200 * time.Millisecond):
	}
	close(dl.release)
	<-done
	<-ended
	if len(base.sends) != 2 || len(base.deletes) != 1 {
		t.Fatalf("sends=%+v deletes=%+v", base.sends, base.deletes)
	}
	loop.maybeRetryOutbound(time.Now().Add(2 * time.Hour))
	if len(base.sends) != 2 {
		t.Fatalf("late retry: %+v", base.sends)
	}
}

func TestProgress_FirstSendSerializesRetrySweep(t *testing.T) {
	base := &recChannel{}
	db, _ := newProgressTurn(t, base, "")
	dl := &progressRetryChannel{recChannel: base, started: make(chan struct{}, 2), release: make(chan struct{})}
	srv := NewServer(db, nil, dl, nil, 0, "")
	sent := make(chan struct{})
	go func() { _, _ = srv.submitStatus(snapshot("1", "working")); close(sent) }()
	<-dl.started
	loop := NewLoop(db, &recRunner{}, LoopConfig{Channels: dl})
	swept := make(chan struct{})
	go func() { loop.maybeRetryOutbound(time.Now().Add(time.Hour)); close(swept) }()
	select {
	case <-swept:
		close(dl.release)
		<-sent
		t.Fatal("sweep passed first send")
	case <-time.After(200 * time.Millisecond):
	}
	close(dl.release)
	<-sent
	<-swept
	if len(base.sends) != 1 {
		t.Fatalf("duplicate sends: %+v", base.sends)
	}
}

func TestProgress_StaleSweepAfterEndDoesNotSend(t *testing.T) {
	base := &recChannel{failSend: true}
	db, srv := newProgressTurn(t, base, "")
	if err := srv.mcpSubmitStatus("t1", "working"); err != nil {
		t.Fatal(err)
	}
	rows, err := feeds.PendingOutbound(context.Background(), db.Store, time.Now().Add(time.Hour), 100)
	if err != nil || len(rows) != 1 {
		t.Fatalf("pending: %+v %v", rows, err)
	}
	srv.turnEngine().FinishTurn(base, "t1", turn.EndDone)
	base.failSend = false
	loop := NewLoop(db, &recRunner{}, LoopConfig{Channels: base})
	if !loop.q.RetryProgress(time.Now().Add(time.Hour), rows[0]) {
		t.Fatal("status not handled")
	}
	if len(base.sends) != 1 {
		t.Fatalf("late send: %+v", base.sends)
	}
}
