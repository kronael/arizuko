package turn

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kronael/arizuko/chanlib"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/ipc"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/objstore/dynstore/dyntest"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/storetest"
	"github.com/kronael/arizuko/store/turns"
)

func TestMain(m *testing.M) {
	if err := dyntest.Setup(); err != nil {
		fmt.Fprintf(os.Stderr, "dyntest: %v\n", err)
		os.Exit(1)
	}
	code := m.Run()
	dyntest.Shutdown()
	os.Exit(code)
}

const progressJID = "slack:T/C/U"

// progressTurn opens addressed turn t1 in folder demo on progressJID and
// answers a status-only engine over its store.
func progressTurn(t *testing.T) (*store.Store, *Engine) {
	t.Helper()
	st := storetest.OpenMem(t)
	if err := groups.PutGroupRow(st, core.Group{Folder: "demo"}); err != nil {
		t.Fatal(err)
	}
	if _, err := turns.OpenTurnContext(st, "t1", "demo", "", progressJID, "u1", "", nil); err != nil {
		t.Fatal(err)
	}
	if err := turns.SetTurnAddressed(st, "t1", true); err != nil {
		t.Fatal(err)
	}
	return st, New(Config{}, st, nil)
}

// seedTurn writes a turn_context row with the attributes verbatim.
func seedTurn(t *testing.T, st *store.Store, turnID string, attrs map[string]string) {
	t.Helper()
	if err := st.WriteEntities(t.Context(), nil, objstore.Write{
		Op: objstore.Put, Entity: schema.TurnContexts,
		Key: objstore.Key{Partition: schema.OwnerRoutd, Sort: turnID}, Attrs: attrs,
	}); err != nil {
		t.Fatalf("seed turn %s: %v", turnID, err)
	}
}

// submit is routd's submit_status: under the turn's lock, an open turn folds
// the declaration into its progress.
func submit(e *Engine, ch Channels, status ipc.TurnStatus) (ipc.TurnStatusAck, error) {
	unlock := Lock(status.TurnID)
	defer unlock()
	tc, ok := turns.TurnContextOf(e.st, status.TurnID)
	if !ok {
		return ipc.TurnStatusAck{}, fmt.Errorf("no turn context for turn_id")
	}
	if CallbackClosed(tc) || !schema.IsActiveTurnState(tc.State) {
		return ipc.TurnStatusAck{}, nil
	}
	return e.SubmitProgress(ch, tc, status)
}

func snapshot(call string, labels ...string) ipc.TurnStatus {
	var todos []string
	for _, label := range labels {
		todos = append(todos, fmt.Sprintf(`{"content":%q,"status":"pending"}`, label))
	}
	return ipc.TurnStatus{TurnID: "t1", Source: "claude", Snapshot: []byte(fmt.Sprintf(`{"hook_event_name":"PostToolUse","tool_name":"TodoWrite","session_id":"s","tool_use_id":%q,"tool_input":{"todos":[%s]}}`, call, strings.Join(todos, ",")))}
}

func statusRows(t *testing.T, st *store.Store, jid string) []core.Message {
	t.Helper()
	msgs, err := messages.MessagesSince(st, jid, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	var rows []core.Message
	for _, m := range msgs {
		if m.Verb == VerbStatus {
			rows = append(rows, m)
		}
	}
	return rows
}

// queryCounter counts the queries that reach the store.
type queryCounter struct {
	objstore.Store
	queries int
}

func (c *queryCounter) Query(ctx context.Context, q objstore.Query) ([]objstore.Item, error) {
	c.queries++
	return c.Store.Query(ctx, q)
}

var errSend = sendErr("send failed")

// sendErr is a 503 from the adapter: a transient refusal.
type sendErr string

func (e sendErr) Error() string       { return string(e) }
func (e sendErr) HTTPStatusCode() int { return 503 }

// recChannel answers itself for every jid, advertises edit and delete, and
// records what it was asked to send.
type recChannel struct {
	mu       sync.Mutex
	sends    []string
	edits    []string
	failSend bool
}

func (d *recChannel) Channel(_, _ string) (Channel, bool) { return d, false }

func (d *recChannel) SendOptionsCtx(_ context.Context, _, text string, _ []chanlib.Option, _, _, _, idem, _ string) (string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.sends = append(d.sends, text)
	if d.failSend {
		return "", errSend
	}
	return "pid-" + idem, nil
}

func (d *recChannel) Edit(_ context.Context, _, _, content, _ string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.edits = append(d.edits, content)
	return nil
}

func (d *recChannel) HasCap(capability string) bool {
	return capability == "edit" || capability == "delete"
}

func (d *recChannel) SendAlbum(string, []chanlib.AlbumItem, string, string, string, string, string) ([]string, error) {
	return nil, chanlib.ErrUnsupported
}

func (d *recChannel) SendFile(_, _, _, _, _, _, _, _, _ string) (string, error) { return "", nil }
func (d *recChannel) SendVoice(_, _, _, _, _, _ string) (string, error)         { return "", nil }
func (d *recChannel) Like(context.Context, string, string, string) error        { return nil }
func (d *recChannel) Delete(context.Context, string, string, string) error      { return nil }
func (d *recChannel) Pin(context.Context, string, string) error                 { return nil }
func (d *recChannel) Unpin(context.Context, string, string, bool) error         { return nil }
func (d *recChannel) Typing(string, string, bool) error                         { return nil }
func (d *recChannel) Post(context.Context, string, string, []string) (string, error) {
	return "", nil
}
func (d *recChannel) Forward(context.Context, string, string, string) (string, error) {
	return "", nil
}
func (d *recChannel) Quote(context.Context, string, string, string) (string, error) {
	return "", nil
}
func (d *recChannel) Dislike(context.Context, string, string) error { return nil }
func (d *recChannel) SetSuggestions(context.Context, string, []core.PanePrompt) error {
	return nil
}
func (d *recChannel) SetName(context.Context, string, string) error { return nil }
func (d *recChannel) PostRoundDone(string, string, string, string) error {
	return nil
}
func (d *recChannel) FetchHistory(context.Context, string, time.Time, int) ([]byte, error) {
	return nil, nil
}
