package routd

import (
	"strings"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/store/turns"
)

// An outage in folder a holds every folder. Folder b's chat meets the hold on
// each poll; the log names the folder and the time of the next probe once for
// that breaker episode, and again when a new refusal starts another episode.
func TestAdmissionHoldLogsOncePerEpisodeAndChat(t *testing.T) {
	logs := captureLogs(t)
	db, l, _, _ := pauseFixture(t, "outage")
	now := time.Now().UTC()
	l.q.SetClock(func() time.Time { return now })
	pauseInput(t, db, "web:a", "refused", "u", "first", now)
	processPauseChat(t, l, "web:a")
	pauseInput(t, db, "web:b", "held", "v", "second", now)
	processPauseChat(t, l, "web:b")
	for range 2 {
		if err := l.replay("held"); err != nil {
			t.Fatal(err)
		}
	}
	control, _, _ := turns.ReadTurnControl(t.Context(), db.Store)
	line := "admission holds the turn"
	got := logs.String()
	if n := strings.Count(got, line); n != 1 {
		t.Fatalf("hold lines = %d, want 1: %s", n, got)
	}
	for _, want := range []string{"folder=b", "jid=web:b", "reason=outage", "next_probe_at=" + core.TS(control.NextProbeAt)} {
		if !strings.Contains(got, want) {
			t.Fatalf("hold line lacks %q: %s", want, got)
		}
	}
	if _, err := turns.OpenTurnContext(db.Store, "later", "a", "", "web:a", "u", "", nil); err != nil {
		t.Fatal(err)
	}
	later, _ := turns.TurnContextOf(db.Store, "later")
	if _, err := l.q.Refuse(later, "outage", time.Time{}); err != nil {
		t.Fatal(err)
	}
	if err := l.replay("held"); err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(logs.String(), line); n != 2 {
		t.Fatalf("hold lines after a new episode = %d, want 2", n)
	}
}
