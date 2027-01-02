package router

import (
	"testing"

	"github.com/kronael/arizuko/core"
)

// A verb-scoped route must match a verb="message" message when the verb
// predicate is ignored (send-authz path), but stay strict under RouteMatches.
func TestRouteMatchesIgnoreVerb(t *testing.T) {
	r := core.Route{Match: "chat_jid=slack:T/channel/C0B4 verb=mention"}
	msg := core.Message{ChatJID: "slack:T/channel/C0B4", Verb: "message"}

	if RouteMatches(r, msg) {
		t.Fatal("RouteMatches: verb=mention route must not match a verb=message msg")
	}
	if !RouteMatchesIgnoreVerb(r, msg) {
		t.Fatal("RouteMatchesIgnoreVerb: verb=mention route must match when verb is ignored")
	}
	// Non-verb predicates still filter — a different chat_jid must not match.
	other := core.Message{ChatJID: "slack:T/channel/OTHER", Verb: "message"}
	if RouteMatchesIgnoreVerb(r, other) {
		t.Fatal("RouteMatchesIgnoreVerb: chat_jid predicate must still apply")
	}
}

func TestRouteMatchesChat(t *testing.T) {
	cases := []struct {
		match, matchJID, rejectJID string
	}{
		{"chat_jid=github:o/r/pr/* sender=github:alice", "github:o/r/pr/7", "github:o/other/pr/7"},
		{"chat_jid=discord:g/c at=helper", "discord:g/c", "discord:g/other"},
		{"chat_jid=discord:g/c verb=mention", "discord:g/c", "discord:g/other"},
	}
	for _, tc := range cases {
		r := core.Route{Match: tc.match}
		if !RouteMatchesChat(r, tc.matchJID) {
			t.Errorf("RouteMatchesChat(%q, %q) = false, want true", tc.match, tc.matchJID)
		}
		if RouteMatchesChat(r, tc.rejectJID) {
			t.Errorf("RouteMatchesChat(%q, %q) = true, want false", tc.match, tc.rejectJID)
		}
	}
}
