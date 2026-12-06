package routes

import (
	"testing"

	"github.com/kronael/arizuko/groupfolder"
	"github.com/kronael/arizuko/store/storetest"
)

func TestRouteToken_InsertLookup(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()

	raw := GenRouteToken()
	if err := InsertRouteToken(s, raw, RouteToken{
		JID:         "web:acme",
		OwnerFolder: "acme",
	}); err != nil {
		t.Fatal(err)
	}

	got, ok := LookupRouteToken(s, raw)
	if !ok {
		t.Fatal("lookup failed")
	}
	if got.JID != "web:acme" || got.OwnerFolder != "acme" {
		t.Fatalf("bad lookup: %+v", got)
	}
}

func TestRouteToken_LookupUnknown(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()
	if _, ok := LookupRouteToken(s, "bogus"); ok {
		t.Fatal("unknown token returned ok")
	}
	if _, ok := LookupRouteToken(s, ""); ok {
		t.Fatal("empty token returned ok")
	}
}

func TestRouteToken_Validation(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()
	if err := InsertRouteToken(s, "", RouteToken{JID: "web:a", OwnerFolder: "a"}); err == nil {
		t.Fatal("empty token accepted")
	}
	if err := InsertRouteToken(s, GenRouteToken(), RouteToken{JID: "", OwnerFolder: "a"}); err == nil {
		t.Fatal("empty jid accepted")
	}
	if err := InsertRouteToken(s, GenRouteToken(), RouteToken{JID: "bogus:foo", OwnerFolder: "a"}); err == nil {
		t.Fatal("non-web/hook jid accepted")
	}
}

func TestRouteToken_List(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()

	mustInsert := func(jid, owner string) {
		if err := InsertRouteToken(s, GenRouteToken(), RouteToken{JID: jid, OwnerFolder: owner}); err != nil {
			t.Fatal(err)
		}
	}
	mustInsert("web:acme", "acme")
	mustInsert("hook:acme/github", "acme")
	mustInsert("web:other", "other")

	got := ListRouteTokens(s, "acme")
	if len(got) != 2 {
		t.Fatalf("want 2 tokens, got %d", len(got))
	}
	other := ListRouteTokens(s, "other")
	if len(other) != 1 {
		t.Fatalf("want 1 token for other, got %d", len(other))
	}
}

// TestRouteToken_ContextRoundTrip: the optional link context (ROUTING.md
// context) written by InsertRouteToken comes back verbatim from Lookup and
// List; a context-less token stays empty (NULL at rest).
func TestRouteToken_ContextRoundTrip(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()

	if err := InsertRouteToken(s, "raw-ctx", RouteToken{
		JID: "web:acme", OwnerFolder: "acme",
		Context: "bug reports; triage, don't chat",
	}); err != nil {
		t.Fatalf("insert with context: %v", err)
	}
	if err := InsertRouteToken(s, "raw-plain", RouteToken{
		JID: "hook:acme/github", OwnerFolder: "acme",
	}); err != nil {
		t.Fatalf("insert without context: %v", err)
	}

	row, ok := LookupRouteToken(s, "raw-ctx")
	if !ok || row.Context != "bug reports; triage, don't chat" {
		t.Fatalf("lookup = (%+v, %v)", row, ok)
	}
	row, ok = LookupRouteToken(s, "raw-plain")
	if !ok || row.Context != "" {
		t.Fatalf("context-less lookup = (%+v, %v)", row, ok)
	}

	byJID := map[string]string{}
	for _, r := range ListRouteTokens(s, "acme") {
		byJID[r.JID] = r.Context
	}
	if byJID["web:acme"] != "bug reports; triage, don't chat" || byJID["hook:acme/github"] != "" {
		t.Fatalf("list contexts = %+v", byJID)
	}
}

func TestRouteToken_Revoke(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()

	raw := GenRouteToken()
	if err := InsertRouteToken(s, raw, RouteToken{JID: "web:acme", OwnerFolder: "acme"}); err != nil {
		t.Fatal(err)
	}

	// Wrong owner — no rows deleted, no error.
	ok, err := RevokeRouteToken(s, "web:acme", "intruder")
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Fatal("wrong-owner revoke should not succeed")
	}
	if _, ok := LookupRouteToken(s, raw); !ok {
		t.Fatal("token disappeared after wrong-owner revoke")
	}

	// Correct owner — row deleted, lookup fails.
	ok, err = RevokeRouteToken(s, "web:acme", "acme")
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Fatal("correct-owner revoke returned false")
	}
	if _, ok := LookupRouteToken(s, raw); ok {
		t.Fatal("token still resolves after revoke")
	}
}

func TestRouteTokenJIDKind(t *testing.T) {
	cases := []struct{ jid, want string }{
		{"web:acme", "chat"},
		{"web:a/b/c", "chat"},
		{"hook:a/b", "hook"},
		{"telegram:user/1", ""},
		{"", ""},
	}
	for _, tc := range cases {
		if got := RouteTokenJIDKind(tc.jid); got != tc.want {
			t.Errorf("RouteTokenJIDKind(%q)=%q want %q", tc.jid, got, tc.want)
		}
	}
}

// `token issue chat <folder> <suffix>` mints `web:<folder>/<suffix>`, so a JID
// parse gives `<folder>/<suffix>` — not a folder, matching no row, and the
// revoke died with "token not found or wrong owner". The owner is a column;
// read it (BUGS L52).
func TestRouteTokenOwner_ReadsTheColumnForASuffixedJID(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()

	for _, jid := range []string{"web:eval", "web:eval/egress624"} {
		if err := InsertRouteToken(s, GenRouteToken(), RouteToken{
			JID: jid, OwnerFolder: "eval",
		}); err != nil {
			t.Fatal(err)
		}
		owner, ok := RouteTokenOwner(s, jid)
		if !ok || owner != "eval" {
			t.Errorf("RouteTokenOwner(%q) = %q, %v; want \"eval\", true", jid, owner, ok)
		}
		// The owner it reports is the one RevokeRouteToken needs.
		revoked, err := RevokeRouteToken(s, jid, owner)
		if err != nil {
			t.Fatal(err)
		}
		if !revoked {
			t.Errorf("revoking %q with the owner off its own row deleted nothing", jid)
		}
	}

	if _, ok := RouteTokenOwner(s, "web:eval/gone"); ok {
		t.Error("an absent JID reported an owner")
	}

	// Why the column and not a parse: JidFolder returns the whole remainder for
	// a web: JID, which is the suffixed token's failure. Do NOT "fix" JidFolder
	// to strip a segment — a folder-level chat JID has no suffix, so stripping
	// breaks the common case and moves the asymmetry.
	if got := groupfolder.JidFolder("web:eval/egress624"); got == "eval" {
		t.Error("JidFolder now strips the suffix; re-read BUGS L52 before relying on it")
	}
}
