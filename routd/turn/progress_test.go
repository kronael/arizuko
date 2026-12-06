package turn

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/ipc"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/storetest"
)

func TestProgress_BoundedSafeChecklist(t *testing.T) {
	active := strings.Repeat("界", 1500) + " @everyone *bold*\nnext\u202e"
	progress := &turnProgress{sources: map[string][]progressItem{"claude": {
		{Content: "first", Status: "pending"},
		{Content: active, Status: "in_progress"},
		{Content: "last", Status: "pending"},
	}}}
	text := renderChecklist(progress)
	if len(ProgressMark+text) > 1999 || !utf8.ValidString(text) || !strings.Contains(text, "⏳ 界") || !strings.Contains(text, "tasks omitted") {
		t.Fatalf("bad bounded render: %d %q", len(ProgressMark+text), text)
	}
	safe := safeProgressText("@everyone *bold* _italic_ `code`\nnext\u202e")
	if strings.ContainsAny(safe, "@*_`\n\u202e") {
		t.Fatalf("unsafe: %q", safe)
	}
	if len(ProgressMark+boundProgress(safeProgressText(strings.Repeat("界", 1000)))) > 1999 {
		t.Fatal("fallback exceeds wire limit")
	}
}

func TestProgress_UnsentRowKeepsLatestText(t *testing.T) {
	dl := &recChannel{failSend: true}
	st, e := progressTurn(t)
	if _, err := submit(e, dl, snapshot("1", "old")); err != nil {
		t.Fatal(err)
	}
	if _, err := submit(e, dl, snapshot("2", "new")); err != nil {
		t.Fatal(err)
	}
	rows := statusRows(t, st, progressJID)
	if len(rows) != 1 || rows[0].PlatformID != "" || !strings.Contains(rows[0].Content, "new") {
		t.Fatalf("unsent row: %+v", rows)
	}
	value, _ := e.progress.Load("t1")
	if !value.(*turnProgress).lastPublished.IsZero() {
		t.Fatal("failed send marked published")
	}
}

func TestProgress_ReminderTimeAndChecklist(t *testing.T) {
	start := time.Now()
	progress := &turnProgress{}
	if ack := progress.reminder(start, start.Add(179*time.Second)); ack.Remind || ack.ReminderAfterMS == nil || *ack.ReminderAfterMS != 1000 {
		t.Fatalf("early: %+v", ack)
	}
	if !progress.reminder(start, start.Add(180*time.Second)).Remind {
		t.Fatal("time did not remind")
	}
	progress.calls = map[string]bool{"1": true, "2": true, "3": true, "4": true, "5": true, "6": true, "7": true, "8": true}
	if progress.reminder(start, start.Add(181*time.Second)).Remind {
		t.Fatal("second trigger reminded")
	}
	progress = &turnProgress{active: true, calls: progress.calls}
	if progress.reminder(start, start.Add(time.Hour)).Remind {
		t.Fatal("checklist reminded")
	}
}

func TestProgress_ReminderTimeAndCallRace(t *testing.T) {
	st := storetest.OpenMem(t)
	seedTurn(t, st, "t1", map[string]string{"folder": "demo", "chat_jid": progressJID, "state": "running", "started_at": core.TS(time.Now().Add(-4 * time.Minute))})
	e := New(Config{}, st, nil)
	e.progress.Store("t1", &turnProgress{calls: map[string]bool{"1": true, "2": true, "3": true, "4": true, "5": true, "6": true, "7": true}, sources: make(map[string][]progressItem), seen: make(map[string]bool)})
	raw := `{"hook_event_name":"PostToolUse","tool_name":"Read","session_id":"s","tool_use_id":"8","tool_input":{}}`
	results := make(chan ipc.TurnStatusAck, 2)
	var group sync.WaitGroup
	for _, status := range []ipc.TurnStatus{{TurnID: "t1"}, {TurnID: "t1", Source: "claude", Snapshot: []byte(raw)}} {
		group.Add(1)
		go func() {
			defer group.Done()
			ack, err := submit(e, &recChannel{}, status)
			if err != nil {
				t.Error(err)
			}
			results <- ack
		}()
	}
	group.Wait()
	close(results)
	count := 0
	for ack := range results {
		if ack.Remind {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("reminders = %d", count)
	}
}

func TestProgress_ReducerLifecycle(t *testing.T) {
	_, e := progressTurn(t)
	progress := &turnProgress{sources: make(map[string][]progressItem), seen: make(map[string]bool), calls: make(map[string]bool)}
	e.progress.Store("t1", progress)
	apply := func(source, raw string) (string, bool) {
		t.Helper()
		return progress.reduceProgress(ipc.TurnStatus{TurnID: "t1", Source: source, Snapshot: json.RawMessage(raw)})
	}
	claude := `{"hook_event_name":"PostToolUse","tool_name":"TaskCreate","session_id":"s","tool_use_id":"1","tool_input":{"subject":"Build","activeForm":"Building"},"tool_response":{"task":{"id":"1","subject":"Build"}}}`
	if text, ok := apply("claude", claude); !ok || text != "☐ Build" {
		t.Fatalf("create: %q %v", text, ok)
	}
	if _, ok := apply("claude", claude); ok {
		t.Fatal("duplicate published")
	}
	update := `{"hook_event_name":"PostToolUse","tool_name":"TaskUpdate","session_id":"s","tool_use_id":"2","tool_input":{"taskId":"1","status":"in_progress"},"tool_response":{"success":true,"taskId":"1"}}`
	if text, ok := apply("claude", update); !ok || text != "⏳ Building" {
		t.Fatalf("update: %q %v", text, ok)
	}
	list := `{"hook_event_name":"PostToolUse","tool_name":"TaskList","session_id":"s","tool_use_id":"3","tool_input":{},"tool_response":{"tasks":[{"id":"2","subject":"Test","status":"pending"}]}}`
	if text, ok := apply("claude", list); !ok || text != "⏳ Building\n☐ Test" {
		t.Fatalf("list: %q %v", text, ok)
	}
	get := `{"hook_event_name":"PostToolUse","tool_name":"TaskGet","session_id":"s","tool_use_id":"get","tool_input":{"taskId":"3"},"tool_response":{"task":{"id":"3","subject":"Ship","status":"completed"}}}`
	if text, ok := apply("claude", get); !ok || text != "⏳ Building\n☐ Test\n☑ Ship" {
		t.Fatalf("get: %q %v", text, ok)
	}
	failed := `{"hook_event_name":"PostToolUse","tool_name":"TaskUpdate","session_id":"s","tool_use_id":"fail","tool_input":{"taskId":"3","status":"deleted"},"tool_response":{"success":false}}`
	if _, ok := apply("claude", failed); ok {
		t.Fatal("failed update published")
	}
	deleted := `{"hook_event_name":"PostToolUse","tool_name":"TaskUpdate","session_id":"s","tool_use_id":"delete","tool_input":{"taskId":"3","status":"deleted"},"tool_response":{"success":true,"taskId":"3"}}`
	if text, ok := apply("claude", deleted); !ok || text != "⏳ Building\n☐ Test" {
		t.Fatalf("delete: %q %v", text, ok)
	}
	bad := `{"hook_event_name":"PostToolUse","tool_name":"TodoWrite","session_id":"s","tool_use_id":"4","tool_input":{"todos":[{"content":"bad","status":"pending","activeForm":null}]}}`
	if _, ok := apply("claude", bad); ok {
		t.Fatal("malformed snapshot published")
	}
	for _, tc := range []struct{ name, item string }{
		{"missing label", `{"status":"pending"}`},
		{"missing status", `{"content":"bad"}`},
		{"invalid status", `{"content":"bad","status":"invalid"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before, _ := json.Marshal(progress.sources)
			raw := `{"hook_event_name":"PostToolUse","tool_name":"TodoWrite","session_id":"s","tool_use_id":"` + tc.name + `","tool_input":{"todos":[` + tc.item + `]}}`
			_, ok := apply("claude", raw)
			after, _ := json.Marshal(progress.sources)
			if ok || string(after) != string(before) {
				t.Fatalf("malformed snapshot changed progress: %s", after)
			}
		})
	}
	child := `{"hook_event_name":"PostToolUse","tool_name":"TodoWrite","agent_id":"child","session_id":"s","tool_use_id":"5","tool_input":{"todos":[]}}`
	if _, ok := apply("claude", child); ok {
		t.Fatal("child snapshot published")
	}
	if _, ok := progress.reduceProgress(ipc.TurnStatus{TurnID: "t1", Text: "fallback"}); ok {
		t.Fatal("fallback replaced checklist")
	}
	clear := `{"hook_event_name":"PostToolUse","tool_name":"TodoWrite","session_id":"s","tool_use_id":"6","tool_input":{"todos":[]}}`
	if text, ok := apply("claude", clear); !ok || text != "No remaining tasks." {
		t.Fatalf("clear: %q %v", text, ok)
	}
	e.FinishTurn(nil, "t1", EndDone)
	if _, ok := e.progress.Load("t1"); ok {
		t.Fatal("state survived end")
	}
}

func TestProgressFlushReadsOnlyDueUpdates(t *testing.T) {
	_, raw := storetest.OpenRaw(t)
	counter := &queryCounter{Store: raw}
	e := New(Config{}, store.NewOver(counter), nil)
	now := time.Now()
	for i := range 40 {
		e.progress.Store(fmt.Sprint(i), &turnProgress{pendingText: "changed", lastPublished: now})
	}
	e.FlushProgress(nil, now.Add(time.Second))
	if got := counter.queries; got != 0 {
		t.Fatalf("not-due progress made %d store reads", got)
	}
}
