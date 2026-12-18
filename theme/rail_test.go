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

func TestShellWrapsABodyInTheRailAndContentColumn(t *testing.T) {
	got := Shell("routd", "/dash/services/", true, "<h1>routd</h1>")
	for _, want := range []string{`<nav class="rail"`, `aria-current="page"`, `<div class="page-wide"><div id="content"><h1>routd</h1>`, "services"} {
		if !strings.Contains(got, want) {
			t.Errorf("Shell lacks %s", want)
		}
	}
	if strings.Contains(Shell("x", "/dash/", false, ""), `aria-label="audit"`) {
		t.Error("a non-operator sees the audit link")
	}
}

func TestFigsRendersOneRowAndLinksOnlyWhenAsked(t *testing.T) {
	got := Figs(Fig{Label: "Groups", N: "4"}, Fig{Label: "Errored <chats>", N: "2", Href: "/dash/activity/", Warn: true})
	for _, want := range []string{`<dl class="figs">`, `<dt>Groups</dt><dd>4</dd>`, `<div class="warn">`, `<a href="/dash/activity/">2</a>`, "Errored &lt;chats&gt;"} {
		if !strings.Contains(got, want) {
			t.Errorf("Figs lacks %s in %s", want, got)
		}
	}
	if strings.Count(got, "<a ") != 1 {
		t.Errorf("only the figure with an Href links: %s", got)
	}
}
