package routd

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/kronael/arizuko/ipc"
	"github.com/kronael/arizuko/routd/turn"
)

func TestProgress_MergedSnapshots(t *testing.T) {
	dl := &recChannel{}
	db, srv := newProgressTurn(t, dl, "")
	claude := `{"hook_event_name":"PostToolUse","tool_name":"TodoWrite","session_id":"s1","tool_use_id":"c1","tool_input":{"todos":[{"content":"Build","status":"pending"}]}}`
	codex := `{"hook_event_name":"PostToolUse","tool_name":"update_plan","session_id":"s2","tool_use_id":"c2","tool_input":{"plan":[{"step":"Test","status":"in_progress"}]},"tool_response":"Plan updated"}`
	for _, status := range []ipc.TurnStatus{{TurnID: "t1", Source: "claude", Snapshot: json.RawMessage(claude)}, {TurnID: "t1", Source: "codex", Snapshot: json.RawMessage(codex)}} {
		if _, err := srv.submitStatus(status); err != nil {
			t.Fatal(err)
		}
	}
	srv.flushProgress(time.Now().Add(turn.ProgressInterval))
	rows := statusRows(t, db, progressJID)
	if len(dl.sends) != 1 || len(dl.edits) != 1 || len(rows) != 1 || dl.edits[0].platformID != rows[0].PlatformID || !strings.Contains(rows[0].Content, "☐ Build\n⏳ Test") {
		t.Fatalf("sends=%+v edits=%+v rows=%+v", dl.sends, dl.edits, rows)
	}
	replacement := `{"hook_event_name":"PostToolUse","tool_name":"TodoWrite","session_id":"s1","tool_use_id":"c3","tool_input":{"todos":[{"content":"Ship","status":"completed"}]}}`
	if _, err := srv.submitStatus(ipc.TurnStatus{TurnID: "t1", Source: "claude", Snapshot: json.RawMessage(replacement)}); err != nil {
		t.Fatal(err)
	}
	srv.flushProgress(time.Now().Add(2 * turn.ProgressInterval))
	rows = statusRows(t, db, progressJID)
	if !strings.Contains(rows[0].Content, "☑ Ship\n⏳ Test") {
		t.Fatalf("replacement: %+v", rows)
	}
}
