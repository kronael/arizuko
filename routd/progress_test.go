package routd

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kronael/arizuko/chanlib"
	"github.com/kronael/arizuko/chanreg"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/ipc"
	apiv1 "github.com/kronael/arizuko/routd/api/v1"
	"github.com/kronael/arizuko/routd/turn"
	runedv1 "github.com/kronael/arizuko/runed/api/v1"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/turns"
)

const progressJID = "slack:T/C/U"

func (s *Server) mcpSubmitStatus(turnID, text string) error {
	unlock := turn.Lock(turnID)
	s.turnEngine().ExpireProgress(turnID)
	unlock()
	_, err := s.submitStatus(ipc.TurnStatus{TurnID: turnID, Text: text})
	return err
}

func newProgressTurn(t *testing.T, dl *recChannel, returnTo string) (*DB, *Server) {
	t.Helper()
	db, err := OpenMem()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
		t.Fatal(err)
	}
	srv := NewServer(db, nil, dl, nil, 0, "")
	if _, err := turns.OpenTurnContext(db.Store, "t1", "demo", "", progressJID, "u1", returnTo, nil); err != nil {
		t.Fatal(err)
	}
	if err := turns.SetTurnAddressed(db.Store, "t1", true); err != nil {
		t.Fatal(err)
	}
	return db, srv
}

func TestProgress_UnaddressedTurnDoesNotPublish(t *testing.T) {
	dl := &recChannel{}
	db, srv := newProgressTurn(t, dl, "")
	if err := turns.SetTurnAddressed(db.Store, "t1", false); err != nil {
		t.Fatal(err)
	}
	if err := srv.mcpSubmitStatus("t1", "working"); err != nil {
		t.Fatal(err)
	}
	if len(dl.sends) != 0 || len(statusRows(t, db, progressJID)) != 0 {
		t.Fatalf("unaddressed turn published: sends=%+v", dl.sends)
	}
}

func statusRows(t *testing.T, db *DB, jid string) []core.Message {
	t.Helper()
	msgs, err := messages.MessagesSince(db.Store, jid, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	var rows []core.Message
	for _, m := range msgs {
		if m.Verb == turn.VerbStatus {
			rows = append(rows, m)
		}
	}
	return rows
}

func TestProgress_EqualTextIsNoOp(t *testing.T) {
	dl := &recChannel{}
	db, srv := newProgressTurn(t, dl, "")

	for range 2 {
		if err := srv.mcpSubmitStatus("t1", "verified; writing review"); err != nil {
			t.Fatal(err)
		}
	}
	if len(dl.sends) != 1 || len(dl.edits) != 0 {
		t.Fatalf("equal text: sends=%d edits=%d, want 1 and 0: %+v %+v",
			len(dl.sends), len(dl.edits), dl.sends, dl.edits)
	}
	if rows := statusRows(t, db, progressJID); len(rows) != 1 {
		t.Fatalf("status rows=%d, want 1", len(rows))
	}
}

func TestProgress_NoEditNoMessage(t *testing.T) {
	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })

	dl := &recChannel{noEdit: true}
	db, srv := newProgressTurn(t, dl, "")

	if err := srv.mcpSubmitStatus("t1", "a"); err != nil {
		t.Fatal(err)
	}
	if len(dl.sends) != 0 || len(dl.edits) != 0 {
		t.Fatalf("a channel without edit received progress: sends=%+v edits=%+v", dl.sends, dl.edits)
	}
	if n := countBots(t, db, progressJID); n != 0 {
		t.Fatalf("rows=%d, want 0", n)
	}
	if got := strings.Count(logs.String(), "progress update dropped"); got != 1 {
		t.Fatalf("debug lines=%d, want 1: %s", got, logs.String())
	}
	if !strings.Contains(logs.String(), "turn_id=t1") {
		t.Fatalf("debug line does not name the turn: %s", logs.String())
	}
}

func TestProgress_SecondUpdateEditsAndRewritesRow(t *testing.T) {
	dl := &recChannel{}
	db, srv := newProgressTurn(t, dl, "")

	for _, s := range []string{"first", "second"} {
		if err := srv.mcpSubmitStatus("t1", s); err != nil {
			t.Fatal(err)
		}
	}
	rows := statusRows(t, db, progressJID)
	if len(rows) != 1 || rows[0].Content != "⏳ second" {
		t.Fatalf("row after edit = %+v, want one row reading %q", rows, "⏳ second")
	}
	if len(dl.edits) != 1 || dl.edits[0].content != "⏳ second" {
		t.Fatalf("edits=%+v", dl.edits)
	}
}

func TestProgress_HardEditErrorSurfaces(t *testing.T) {
	dl := &recChannel{editErr: errSend}
	db, srv := newProgressTurn(t, dl, "")

	if err := srv.mcpSubmitStatus("t1", "a"); err != nil {
		t.Fatal(err)
	}
	if err := srv.mcpSubmitStatus("t1", "b"); !errors.Is(err, errSend) {
		t.Fatalf("hard edit error = %v, want errSend", err)
	}
	if len(dl.sends) != 1 {
		t.Fatalf("hard edit error re-posted: sends=%+v", dl.sends)
	}
	if rows := statusRows(t, db, progressJID); rows[0].Content != "⏳ b" {
		t.Fatalf("row rewritten although the platform edit failed: %q", rows[0].Content)
	}
}

func TestProgress_ThreadContextReachesUpdatesAndCompletion(t *testing.T) {
	dl := &recChannel{}
	db, srv := newProgressTurn(t, dl, "")
	if _, err := turns.OpenTurnContext(db.Store, "threaded", "demo", "th-7", progressJID, "u1", "", nil); err != nil {
		t.Fatal(err)
	}
	if err := turns.SetTurnAddressed(db.Store, "threaded", true); err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"first", "second"} {
		if err := srv.mcpSubmitStatus("threaded", text); err != nil {
			t.Fatal(err)
		}
	}
	srv.turnEngine().FinishTurn(dl, "threaded", turn.EndDone)
	if len(dl.edits) != 1 || len(dl.deletes) != 1 {
		t.Fatalf("edits=%+v deletes=%+v", dl.edits, dl.deletes)
	}
	for _, edit := range append(dl.edits, dl.deletes...) {
		if edit.threadID != "th-7" {
			t.Fatalf("edit or delete lost its persisted thread: %+v", edit)
		}
	}
}

func TestProgress_RefusedEditPostsNothing(t *testing.T) {
	dl := &recChannel{editErr: chanlib.ErrUnsupported}
	db, srv := newProgressTurn(t, dl, "")

	if err := srv.mcpSubmitStatus("t1", "a"); err != nil {
		t.Fatal(err)
	}
	if err := srv.mcpSubmitStatus("t1", "b"); !errors.Is(err, chanlib.ErrUnsupported) {
		t.Fatalf("edit error = %v", err)
	}
	if len(dl.sends) != 1 {
		t.Fatalf("ErrUnsupported fell back to a fresh send: %+v", dl.sends)
	}
	if rows := statusRows(t, db, progressJID); len(rows) != 1 || rows[0].Content != "⏳ b" {
		t.Fatalf("rows=%+v, want the single row unchanged", rows)
	}
}

func TestProgress_ResultStatusAlreadyStreamedPostsOnce(t *testing.T) {
	dl := &recChannel{}
	db, srv := newProgressTurn(t, dl, "")

	if err := srv.mcpSubmitStatus("t1", "verified; writing review"); err != nil {
		t.Fatal(err)
	}
	srv.replyForTest(t, "t1", progressJID, "the review")
	_, err := srv.recordTurnResult("t1", apiv1.TurnResult{
		TurnID: "t1", SessionID: "sX", Status: "success",
	})
	if err != nil {
		t.Fatal(err)
	}
	var marks int
	for _, m := range dl.sends {
		if strings.HasPrefix(m.text, turn.ProgressMark) {
			marks++
		}
	}
	if marks != 1 || len(dl.edits) != 0 || len(dl.deletes) != 1 {
		t.Fatalf("progress posts=%d edits=%+v deletes=%+v, want 1 post and its delete: %+v", marks, dl.edits, dl.deletes, dl.sends)
	}
	if len(dl.sends) != 2 || dl.sends[1].text != "the review" {
		t.Fatalf("the reply was lost: %+v", dl.sends)
	}
	if rows := statusRows(t, db, progressJID); len(rows) != 1 {
		t.Fatalf("status rows=%d, want 1", len(rows))
	}
}

func TestProgress_FailedResultUpdateStillDeliversReply(t *testing.T) {
	dl := &recChannel{editErr: errSend}
	_, srv := newProgressTurn(t, dl, "")

	if err := srv.mcpSubmitStatus("t1", "a"); err != nil {
		t.Fatal(err)
	}
	_ = srv.mcpSubmitStatus("t1", "b")
	srv.replyForTest(t, "t1", progressJID, "the answer")
	if last := dl.sends[len(dl.sends)-1]; last.text != "the answer" {
		t.Fatalf("a failed progress edit withheld the reply: %+v", dl.sends)
	}
}

func TestProgress_FirstSendOwedThenRewrittenNotDuplicated(t *testing.T) {
	dl := &recChannel{failSend: true}
	db, srv := newProgressTurn(t, dl, "")

	for _, s := range []string{"first", "second"} {
		if err := srv.mcpSubmitStatus("t1", s); err != nil {
			t.Fatal(err)
		}
	}
	rows := statusRows(t, db, progressJID)
	if len(rows) != 1 || rows[0].Content != "⏳ second" {
		t.Fatalf("rows=%+v, want one owed row reading %q", rows, "⏳ second")
	}
	if len(dl.sends) != 1 || len(dl.edits) != 0 {
		t.Fatalf("sends=%d edits=%d, want the one failed send and no edit", len(dl.sends), len(dl.edits))
	}
}

func TestProgress_DelegatedTurnEditsAtTheReturnTarget(t *testing.T) {
	dl := &recChannel{}
	const origin = "slack:T/ORIGIN/U"
	db, srv := newProgressTurn(t, dl, origin)

	for _, s := range []string{"a", "b"} {
		if err := srv.mcpSubmitStatus("t1", s); err != nil {
			t.Fatal(err)
		}
	}
	if len(dl.sends) != 1 || len(dl.edits) != 1 || dl.edits[0].jid != origin {
		t.Fatalf("sends=%+v edits=%+v, want one send and one edit at %s", dl.sends, dl.edits, origin)
	}
	if rows := statusRows(t, db, origin); len(rows) != 1 || rows[0].Content != "⏳ b" {
		t.Fatalf("rows at the return target = %+v", rows)
	}
}

// A turn posts no progress and no failure notice into a chat that routes give to
// another world. A sibling group of the chat's world, a delegation and a chat no
// route names keep their line.
func TestStatusStaysInsideTheTurnsWorld(t *testing.T) {
	const jid = "slack:T/C/U"
	for name, c := range map[string]struct {
		target, returnTo string
		want             bool
	}{
		"another world":           {"other/desk", "", false},
		"another world, observed": {"other?observe", "", false},
		"a folder per sender":     {"{sender}", "", true},
		"same world":              {"demo/sibling", "", true},
		"no route":                {"", "", true},
		"delegated":               {"other/desk", jid, true},
	} {
		t.Run(name, func(t *testing.T) {
			dl := &recChannel{}
			db := memDB(t)
			srv := NewServer(db, nil, dl, nil, 0, "")
			if c.target != "" {
				doSetRoutes(t, db, []core.Route{{Match: "platform=slack", Target: c.target}})
			}
			if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
				t.Fatal(err)
			}
			if _, err := turns.OpenTurnContext(db.Store, "t1", "demo", "", jid, "u1", c.returnTo, nil); err != nil {
				t.Fatal(err)
			}
			tc, _ := turns.TurnContextOf(db.Store, "t1")
			for _, status := range []turn.Status{{Phase: "progress", Text: "working"}, {Phase: "silent"}} {
				if err := srv.turnEngine().ApplyStatus(dl, tc, jid, status); err != nil {
					t.Fatal(err)
				}
			}
			if got := len(dl.sends) > 0; got != c.want {
				t.Fatalf("status sent=%v, want %v: %+v", got, c.want, dl.sends)
			}
		})
	}
}

func TestProgress_IsTheOnlyProgressWriter(t *testing.T) {
	files := routdSources(t)
	for _, banned := range []struct {
		re      *regexp.Regexp
		allowed []string
	}{
		{regexp.MustCompile(`VerbStatus|ProgressMark|Verb = "status"`), []string{"turn/status.go"}},
		{regexp.MustCompile(`\bTyping\(`), []string{"turn/status.go", "turn/channels.go"}},
	} {
		hits := 0
		for _, f := range files {
			src, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			if m := banned.re.Find(src); m != nil {
				if !slices.Contains(banned.allowed, f) {
					t.Errorf("%s holds %q: progress is declared in %v only", f, m, banned.allowed)
				}
				hits++
			}
		}
		if hits == 0 {
			t.Errorf("no source holds %s: the guard reads nothing", banned.re)
		}
	}
}

// routdSources lists the production sources of routd and its turn engine.
func routdSources(t *testing.T) []string {
	t.Helper()
	var files []string
	for _, glob := range []string{"*.go", "turn/*.go"} {
		matches, err := filepath.Glob(glob)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range matches {
			if !strings.HasSuffix(f, "_test.go") {
				files = append(files, f)
			}
		}
	}
	if len(files) < 50 {
		t.Fatalf("read %d sources: the glob is broken", len(files))
	}
	return files
}

func TestChannels_HasCapReadsTheCapabilityMap(t *testing.T) {
	t.Setenv("CHANNEL_REGISTER_ALLOW_PUBLIC", "1")
	a := newFakeAdapter(t, "pid")
	reg := chanreg.New()
	for name, caps := range map[string]map[string]bool{
		"editd":  {"send_text": true, "edit": true, "thread_root": true},
		"plaind": {"send_text": true},
	} {
		prefix := name + ":"
		if _, err := reg.Register(name, a.srv.URL, []string{prefix}, caps); err != nil {
			t.Fatal(err)
		}
	}
	d := NewChannels(reg, []string{"muted"}, nil)

	for jid, want := range map[string]bool{
		"editd:1":  true,
		"plaind:1": false,
		"nobody:1": false,
		"muted:1":  false,
	} {
		for _, capability := range []string{"edit", "thread_root"} {
			if got := turn.HasCap(d, jid, capability); got != want {
				t.Errorf("turn.HasCap(%s, %s) = %v, want %v", jid, capability, got, want)
			}
		}
		if turn.HasCap(d, jid, "thread_id") {
			t.Errorf("undeclared capability accepted for %s", jid)
		}
	}
}

// progressWithRow opens a turn, streams one status and returns the row it made.
func progressWithRow(t *testing.T, dl *recChannel) (*DB, *Server) {
	t.Helper()
	db, srv := newProgressTurn(t, dl, "")
	if err := srv.mcpSubmitStatus("t1", "working"); err != nil {
		t.Fatal(err)
	}
	if rows := statusRows(t, db, progressJID); len(rows) != 1 || rows[0].PlatformID == "" {
		t.Fatalf("setup: want one delivered status row, got %+v", rows)
	}
	return db, srv
}

func TestProgress_EndDeletesTheLine(t *testing.T) {
	dl := &recChannel{}
	db, srv := progressWithRow(t, dl)

	platformID := statusRows(t, db, progressJID)[0].PlatformID
	srv.replyForTest(t, "t1", progressJID, "done")
	ack, err := srv.recordTurnResult("t1", apiv1.TurnResult{TurnID: "t1", SessionID: "s", Status: "success"})
	if err != nil || !ack.OK || ack.Nudge != "" {
		t.Fatalf("delivered completion: ack=%+v err=%v", ack, err)
	}
	if len(dl.deletes) != 1 || dl.deletes[0] != (sentEdit{jid: progressJID, platformID: platformID}) || len(dl.edits) != 0 {
		t.Fatalf("deletes=%+v edits=%+v, want one delete of %s and no edit", dl.deletes, dl.edits, platformID)
	}
	if rows := statusRows(t, db, progressJID); rows[0].Content != "✓ working" {
		t.Fatalf("row after the delete = %q, want %q", rows[0].Content, "✓ working")
	}
	if tc, _ := turns.TurnContextOf(db.Store, "t1"); tc.State != schema.TurnDone {
		t.Fatalf("turn state = %q, want done", tc.State)
	}
	if len(dl.typings) != 1 || dl.typings[0] != (typingEvent{progressJID, "", false}) {
		t.Fatalf("typings=%+v, want one off on %s", dl.typings, progressJID)
	}
}

func TestProgress_EndDeletesTheLineOfAFailedTurn(t *testing.T) {
	dl := &recChannel{}
	db, srv := progressWithRow(t, dl)

	srv.turnEngine().FinishTurn(dl, "t1", turn.EndFailed)
	if len(dl.deletes) != 1 || len(dl.edits) != 0 {
		t.Fatalf("deletes=%+v edits=%+v, want one delete and no edit", dl.deletes, dl.edits)
	}
	if rows := statusRows(t, db, progressJID); rows[0].Content != "✗ working" {
		t.Fatalf("row after the delete = %q", rows[0].Content)
	}
}

func TestProgress_EndWithoutRowDeletesNothing(t *testing.T) {
	dl := &recChannel{}
	_, srv := newProgressTurn(t, dl, "")

	srv.turnEngine().FinishTurn(dl, "t1", turn.EndDone)
	if len(dl.deletes) != 0 || len(dl.sends) != 0 {
		t.Fatalf("a turn that reported nothing posted: sends=%+v deletes=%+v", dl.sends, dl.deletes)
	}
	if len(dl.typings) != 1 || dl.typings[0].on {
		t.Fatalf("typings=%+v, want one off", dl.typings)
	}
}

func TestProgress_SecondEndDeletesOnce(t *testing.T) {
	dl := &recChannel{}
	_, srv := progressWithRow(t, dl)

	srv.turnEngine().FinishTurn(dl, "t1", turn.EndDone)
	srv.turnEngine().FinishTurn(dl, "t1", turn.EndFailed)
	if len(dl.deletes) != 1 || len(dl.edits) != 0 {
		t.Fatalf("deletes=%+v edits=%+v, want the one delete and nothing after it", dl.deletes, dl.edits)
	}
}

func TestProgress_ClosedEndOnlyMarksTheTurnDone(t *testing.T) {
	dl := &recChannel{}
	db, srv := progressWithRow(t, dl)

	srv.turnEngine().FinishTurn(dl, "t1", turn.EndClosed)
	if len(dl.deletes) != 0 || len(dl.typings) != 0 {
		t.Fatalf("a turn closed under its run ended the run's progress: deletes=%+v typings=%+v", dl.deletes, dl.typings)
	}
	if tc, _ := turns.TurnContextOf(db.Store, "t1"); tc.State != schema.TurnDone {
		t.Fatalf("turn state = %q, want done", tc.State)
	}
}

func TestProgress_FailedDeleteStillFinishesTheTurn(t *testing.T) {
	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	dl := &recChannel{}
	db, srv := progressWithRow(t, dl)
	dl.deleteErr = errSend

	srv.turnEngine().FinishTurn(dl, "t1", turn.EndDone)
	if tc, _ := turns.TurnContextOf(db.Store, "t1"); tc.State != schema.TurnDone {
		t.Fatalf("a failed delete left the turn %q, want done", tc.State)
	}
	if rows := statusRows(t, db, progressJID); rows[0].StatusPhase != "cleared" {
		t.Fatalf("row lost desired delete: %+v", rows[0])
	}
	if !strings.Contains(logs.String(), "level=WARN") || !strings.Contains(logs.String(), "turn_id=t1") {
		t.Fatalf("the failed delete was not logged at Error with the turn: %s", logs.String())
	}
}

func TestProgress_UpdateAfterEndIsDropped(t *testing.T) {
	dl := &recChannel{}
	db, srv := progressWithRow(t, dl)
	srv.turnEngine().FinishTurn(dl, "t1", turn.EndDone)

	if err := srv.mcpSubmitStatus("t1", "late"); err != nil {
		t.Fatal(err)
	}
	if len(dl.deletes) != 1 || len(dl.sends) != 1 || len(dl.edits) != 0 {
		t.Fatalf("a status after the end reached the platform: sends=%+v edits=%+v", dl.sends, dl.edits)
	}
	if rows := statusRows(t, db, progressJID); rows[0].Content != "✓ working" {
		t.Fatalf("row = %q, want it to stay terminal", rows[0].Content)
	}
}

// reportingRunner streams one status under the dispatched turn, then ends the
// way mode says: "ok" records a result, "silent" delivers nothing, "error"
// fails.
type reportingRunner struct {
	srv  *Server
	mode string
}

func (r *reportingRunner) Run(_ context.Context, req runedv1.RunRequest) (runedv1.RunOutcome, error) {
	if err := r.srv.mcpSubmitStatus(req.TurnID, "building"); err != nil {
		return runedv1.RunOutcome{}, err
	}
	switch r.mode {
	case "ok":
		_, _ = turns.RecordTurnResult(r.srv.db.Store, string(req.Folder), req.TurnID, "s", "success", "", turns.TurnUsage{})
		return runedv1.RunOutcome{RunID: "run-r", Outcome: runedv1.OutcomeOK}, nil
	case "error":
		return runedv1.RunOutcome{RunID: "run-r", Outcome: runedv1.OutcomeError, Error: "boom", Terminal: true}, nil
	}
	return runedv1.RunOutcome{RunID: "run-r", Outcome: runedv1.OutcomeOK}, nil
}

func TestProgress_DispatchEndsTheLineByOutcome(t *testing.T) {
	for _, tc := range []struct {
		mode, mark string
		notice     string
	}{
		{"ok", "✓ building", ""},
		{"silent", turn.RenderStatus(turn.Status{Phase: "silent"}), turn.RenderStatus(turn.Status{Phase: "silent"})},
		{"error", turn.RenderStatus(turn.Status{Phase: "final", Cause: "Agent could not complete the request"}), turn.RenderStatus(turn.Status{Phase: "final", Cause: "Agent could not complete the request"})},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			dl := &recChannel{}
			runner := &reportingRunner{mode: tc.mode}
			db, srv := newTypingRoutd(t, runner, dl)
			runner.srv = srv
			const jid = "slack:T/C/P1"
			seedTypingMsg(t, db, srv, jid)

			if err := srv.loop.processGroupMessages(jid); err != nil {
				t.Fatal(err)
			}
			rows := statusRows(t, db, jid)
			if len(rows) != 1 || rows[0].Content != tc.mark {
				t.Fatalf("status rows = %+v, want one reading %q", rows, tc.mark)
			}
			if (tc.notice == "" && (len(dl.deletes) != 1 || len(dl.edits) != 0)) || (tc.notice != "" && (len(dl.deletes) != 0 || len(dl.edits) != 1)) {
				t.Fatalf("deletes=%+v edits=%+v, want one delete and no edit", dl.deletes, dl.edits)
			}
			sent := dl.sentMsgs()
			if tc.notice == "" {
				if len(sent) != 1 {
					t.Fatalf("sends=%+v, want only the status message", sent)
				}
				return
			}
			if len(sent) != 1 || len(dl.edits) != 1 || dl.edits[0].content != tc.notice {
				t.Fatalf("notice did not replace progress: sends=%+v edits=%+v", sent, dl.edits)
			}
		})
	}
}

func TestProgress_RecoveredTurnEditsItsRowWhenItCompletes(t *testing.T) {
	db := memDB(t)
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
		t.Fatal(err)
	}
	before := &recChannel{}
	if _, err := turns.OpenTurnContext(db.Store, "t1", "demo", "", progressJID, "u1", "", nil); err != nil {
		t.Fatal(err)
	}
	if err := turns.SetTurnAddressed(db.Store, "t1", true); err != nil {
		t.Fatal(err)
	}
	if err := NewServer(db, nil, before, nil, 0, "").mcpSubmitStatus("t1", "working"); err != nil {
		t.Fatal(err)
	}

	after := &recChannel{}
	loop := NewLoop(db, &recRunner{}, LoopConfig{Channels: after})
	var mu sync.Mutex
	var recovered []string
	setProcess(loop, func(jid string) error {
		mu.Lock()
		recovered = append(recovered, jid)
		mu.Unlock()
		return nil
	})
	if err := db.PutMessage(core.Message{ID: "t1", ChatJID: progressJID, Sender: "u1",
		Content: "q", Timestamp: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	loop.recoverPending()
	loop.sweepChats(t.Context())
	deadline := time.Now().Add(2 * time.Second)
	for {
		mu.Lock()
		n := len(recovered)
		mu.Unlock()
		if n > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("startup did not re-feed the running turn's chat")
		}
		time.Sleep(10 * time.Millisecond)
	}

	srv := NewServer(db, loop, after, nil, 0, "")
	srv.replyForTest(t, "t1", progressJID, "done")
	ack, err := srv.recordTurnResult("t1", apiv1.TurnResult{TurnID: "t1", SessionID: "s", Status: "success"})
	if err != nil || !ack.OK || ack.Nudge != "" {
		t.Fatalf("delivered completion after restart: ack=%+v err=%v", ack, err)
	}
	if len(after.deletes) != 1 || len(after.edits) != 0 {
		t.Fatalf("after the restart deletes=%+v edits=%+v, want one delete of the persisted message", after.deletes, after.edits)
	}
	if want := before.sends[0]; after.deletes[0].jid != want.jid {
		t.Fatalf("delete went to %s, want %s", after.deletes[0].jid, want.jid)
	}
}

func TestFinishTurn_IsTheOnlyDoneWriter(t *testing.T) {
	writer := regexp.MustCompile(`SetTurnState\([^)]*(?:"done"|TurnDone)`)
	var sites []string
	for _, f := range routdSources(t) {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for range writer.FindAll(src, -1) {
			sites = append(sites, f)
		}
	}
	if len(sites) != 1 || sites[0] != "turn/status.go" {
		t.Fatalf("a turn is marked done at %v, want FinishTurnLocked in turn/status.go alone", sites)
	}
}

func TestProgress_EndDeleteCarriesTheStatusThread(t *testing.T) {
	dl := &recChannel{}
	db, srv := newProgressTurn(t, dl, "")
	if _, err := turns.OpenTurnContext(db.Store, "threaded", "demo", "th-7", progressJID, "u1", "", nil); err != nil {
		t.Fatal(err)
	}
	if err := turns.SetTurnAddressed(db.Store, "threaded", true); err != nil {
		t.Fatal(err)
	}
	if err := srv.mcpSubmitStatus("threaded", "working"); err != nil {
		t.Fatal(err)
	}
	platformID := statusRows(t, db, progressJID)[0].PlatformID

	srv.turnEngine().FinishTurn(dl, "threaded", turn.EndDone)
	want := sentEdit{jid: progressJID, platformID: platformID, threadID: "th-7"}
	if len(dl.deletes) != 1 || dl.deletes[0] != want {
		t.Fatalf("deletes=%+v, want one %+v", dl.deletes, want)
	}
}

// A line is posted only where it can be edited while the turn runs and removed
// when it ends; a sink missing either receives nothing.
func TestProgress_NeedsEditAndDelete(t *testing.T) {
	for _, tc := range []struct {
		name         string
		noEdit, noDe bool
		posts        bool
	}{
		{"both", false, false, true},
		{"no-delete", false, true, false},
		{"no-edit", true, false, false},
		{"neither", true, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dl := &recChannel{noEdit: tc.noEdit, noDelete: tc.noDe}
			db, srv := newProgressTurn(t, dl, "")
			if err := srv.mcpSubmitStatus("t1", "working"); err != nil {
				t.Fatal(err)
			}
			srv.turnEngine().FinishTurn(dl, "t1", turn.EndDone)
			if posted := len(dl.sends) == 1; posted != tc.posts {
				t.Fatalf("sends=%+v, want posted=%v", dl.sends, tc.posts)
			}
			if tc.posts && len(dl.deletes) != 1 {
				t.Fatalf("a posted line was not removed: deletes=%+v", dl.deletes)
			}
			if !tc.posts && (len(dl.edits) != 0 || len(dl.deletes) != 0 || len(statusRows(t, db, progressJID)) != 0) {
				t.Fatalf("a sink that cannot show a line saw one: edits=%+v deletes=%+v", dl.edits, dl.deletes)
			}
		})
	}
}

// A refused delete is logged and leaves the row as the user still sees it.
func TestProgress_RefusedDeleteIsNotRetriedAsAnEdit(t *testing.T) {
	dl := &recChannel{}
	db, srv := progressWithRow(t, dl)
	dl.deleteErr = chanlib.ErrUnsupported

	srv.turnEngine().FinishTurn(dl, "t1", turn.EndFailed)
	if len(dl.deletes) != 1 || len(dl.edits) != 0 {
		t.Fatalf("deletes=%+v edits=%+v, want one attempt and no edit", dl.deletes, dl.edits)
	}
	if rows := statusRows(t, db, progressJID); rows[0].StatusPhase != "cleared" {
		t.Fatalf("row lost desired delete: %+v", rows[0])
	}
}

// A line whose first send never landed has nothing to delete, and the outbound
// sweep must not post it after the turn.
func TestProgress_EndCancelsAnOwedFirstSend(t *testing.T) {
	dl := &recChannel{failSend: true}
	db, srv := newProgressTurn(t, dl, "")
	if err := srv.mcpSubmitStatus("t1", "working"); err != nil {
		t.Fatal(err)
	}

	srv.turnEngine().FinishTurn(dl, "t1", turn.EndDone)
	dl.failSend = false
	NewLoop(db, &recRunner{}, LoopConfig{Channels: dl}).maybeRetryOutbound(time.Now().Add(time.Hour))
	if len(dl.deletes) != 0 || len(dl.sends) != 1 {
		t.Fatalf("sends=%+v deletes=%+v, want the one failed send and nothing after the end", dl.sends, dl.deletes)
	}
}
