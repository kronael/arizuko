package theme

import (
	"strings"
	"testing"
)

func TestRailChatLeavesTheBoostedShell(t *testing.T) {
	out := Rail(NavLinks, "/dash/tasks/", false, "")
	if !strings.Contains(out, `href="/me/" title="chat" aria-label="chat" hx-boost="false"`) {
		t.Fatalf("chat link missing or boosted: %s", out)
	}
	if strings.Contains(out, `href="/dash/services/"`) {
		t.Fatal("operator link shown to a non-operator")
	}
	if !strings.Contains(out, `href="/dash/tasks/" title="tasks" aria-label="tasks" aria-current="page"`) {
		t.Fatal("current page not marked")
	}
}

func TestRailMarksChatCurrent(t *testing.T) {
	out := Rail(NavLinks, "/me/", true, "alice")
	if !strings.Contains(out, `aria-label="chat" aria-current="page" hx-boost="false"`) {
		t.Fatalf("chat not current: %s", out)
	}
	if !strings.Contains(out, `aria-label="alice"`) || !strings.Contains(out, `href="/dash/services/"`) {
		t.Fatal("profile or operator link missing")
	}
}
