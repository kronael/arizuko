package theme

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"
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
	got := Shell(httptest.NewRequest("GET", "/dash/routd/", nil), "routd", "/dash/services/", true, "<h1>routd</h1>")
	for _, want := range []string{`<nav class="rail"`, `aria-current="page"`, `<div class="page-wide"><div id="content"><h1>routd</h1>`, "services"} {
		if !strings.Contains(got, want) {
			t.Errorf("Shell lacks %s", want)
		}
	}
	if strings.Contains(Shell(httptest.NewRequest("GET", "/", nil), "x", "/dash/", false, ""), `aria-label="audit"`) {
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

func TestShellCarriesTheProfileItemTheBrandAndTheAccent(t *testing.T) {
	t.Setenv("ASSISTANT_NAME", "Atlas")
	t.Setenv("DASH_ACCENT_COLOR", "#0a7")
	req := httptest.NewRequest("GET", "/dash/routd/", nil)
	req.Header.Set("X-User-Name", "Alice")
	got := Shell(req, "routd", "/dash/services/", true, "")
	for _, want := range []string{
		`<title>routd — Atlas</title>`,
		`href="/dash/profile/" title="Alice (operator)"`,
		`aria-label="Atlas"`,
		`:root{--accent:#0a7}`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("shell lacks %q", want)
		}
	}
}

func TestDashCells(t *testing.T) {
	if OrDash("  ") != "—" || OrDash("x") != "x" {
		t.Error("OrDash")
	}
	if AbbrTS("") != "—" {
		t.Error("AbbrTS of blank is not a dash")
	}
	got := AbbrTS(time.Now().Add(-3 * time.Hour).Format(time.RFC3339))
	if !strings.Contains(got, ">3h</abbr>") || !strings.Contains(got, `title="20`) {
		t.Errorf("AbbrTS = %s", got)
	}
}

func TestPhoneRailScrollsTheCurrentItemIntoView(t *testing.T) {
	if !strings.Contains(ToggleScript, "nav.rail a[aria-current]") || !strings.Contains(ToggleScript, "scrollIntoView") {
		t.Error("the rail script does not bring the current item into view")
	}
}
