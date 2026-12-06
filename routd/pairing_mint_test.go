package routd

// issue_pairing_link (ROUTING.md): the agent-MCP-only mint on the route_tokens
// resource. Every test drives the REAL agent socket so the injected Gate, the
// route-ownership containment and the kind='pair' write are all exercised.
// Like the other token verbs, issue_pairing_link is NOT in the role:member floor
// — each test delegates it explicitly with grantMCPTools.

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/acl"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/onboarding"
	"github.com/kronael/arizuko/store/routes"
	"github.com/kronael/arizuko/store/schema"
)

// pairingFixture registers folder, routes `match` to it, and delegates the mint.
func pairingFixture(t *testing.T, folder, match string) (*DB, string) {
	t.Helper()
	db, err := OpenMem()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: folder}); err != nil {
		t.Fatal(err)
	}
	if match != "" {
		if _, err := routes.PutRouteRow(db.Store, core.Route{Match: match, Target: folder}); err != nil {
			t.Fatal(err)
		}
	}
	if match == "room=user/42" {
		seedPairingInbound(t, db, "telegram:user/42", "telegram:user/42")
	}
	grantMCPTools(t, db, folder, "issue_pairing_link")
	return db, serveRouteTokensMCP(t, db, folder, "folder:"+folder, "https://x.test")
}

// issuePairing drives the tool and returns the parsed {url, jid}.
func issuePairing(t *testing.T, sock, jid, sender string) (url, gotJID string) {
	t.Helper()
	text, e := callToolText(t, sock, "issue_pairing_link", map[string]any{"jid": jid, "sender": sender})
	if e != "" {
		t.Fatalf("issue_pairing_link(%s) errored: %s", jid, e)
	}
	var out struct {
		URL string `json:"url"`
		JID string `json:"jid"`
	}
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatalf("payload %q not JSON: %v", text, err)
	}
	return out.URL, out.JID
}

// The happy path: a routed JID mints a /pair/ URL whose token is a kind='pair'
// row owned by the folder the JID routes to, and which is NOT a delivery token.
func TestPairingMint_RoutedJID(t *testing.T) {
	db, sock := pairingFixture(t, "hq", "room=user/42")

	url, jid := issuePairing(t, sock, "telegram:user/42", "telegram:user/42")
	if jid != "telegram:user/42" {
		t.Fatalf("jid = %q", jid)
	}
	raw, ok := strings.CutPrefix(url, "https://x.test/pair/")
	if !ok || raw == "" {
		t.Fatalf("url = %q, want https://x.test/pair/<token>", url)
	}

	st := store.NewOver(db.Obj())
	got, err := onboarding.PeekPairing(st, raw)
	if err != nil || got != "telegram:user/42" {
		t.Fatalf("PeekPairing = (%q, %v)", got, err)
	}
	if _, ok := resolveToken(db, raw); ok {
		t.Error("a pairing token resolved as a delivery route token")
	}

	items := tokenItems(t, db)
	if len(items) != 1 {
		t.Fatalf("the mint wrote %d token items, want one", len(items))
	}
	owner, kind := items[0].Attrs["owner_folder"], items[0].Attrs["kind"]
	if items[0].Attrs["jid"] != "telegram:user/42" || owner != "hq" ||
		kind != schema.RouteTokenKindPair {
		t.Errorf("item = %v, want jid telegram:user/42, owner hq, kind pair", items[0].Attrs)
	}
}

// Minting for a JID that does not route to the caller's folder is refused: the
// Gate authorizes the caller against the folder the JID routes to.
func TestPairingMint_ForeignJIDRefused(t *testing.T) {
	db, sock := pairingFixture(t, "hq", "room=user/42")
	// A second folder handles a different chat; hq holds no grant over it.
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "rival"}); err != nil {
		t.Fatal(err)
	}
	if _, err := routes.PutRouteRow(db.Store, core.Route{Match: "room=user/99", Target: "rival"}); err != nil {
		t.Fatal(err)
	}
	seedPairingInbound(t, db, "telegram:user/99", "telegram:user/99")

	_, e := callToolText(t, sock, "issue_pairing_link", map[string]any{
		"jid": "telegram:user/99", "sender": "telegram:user/99",
	})
	if e == "" {
		t.Fatal("minting for another folder's chat was allowed")
	}
	if !strings.Contains(e, "not permitted") {
		t.Errorf("error = %q, want a permission refusal", e)
	}
	if n := len(tokenItems(t, db)); n != 0 {
		t.Errorf("refused mint still wrote %d token items", n)
	}
}

// A JID with no route at all is refused — there is no folder to bind it to.
func TestPairingMint_UnroutedJIDRefused(t *testing.T) {
	_, sock := pairingFixture(t, "hq", "room=user/42")

	_, e := callToolText(t, sock, "issue_pairing_link", map[string]any{
		"jid": "telegram:user/777", "sender": "telegram:user/777",
	})
	if e == "" {
		t.Fatal("minting for an unrouted JID was allowed")
	}
	if !strings.Contains(e, "no route") && !strings.Contains(e, "not permitted") {
		t.Errorf("error = %q, want a route/permission refusal", e)
	}
}

// Ingress surfaces are not identities: a web:/hook:/anon: JID is refused even
// when it routes (SECURITY.md § Pairing needs the consent of the account owner).
func TestPairingMint_IngressSurfacesRefused(t *testing.T) {
	db, sock := pairingFixture(t, "hq", "room=hq")

	for _, jid := range []string{"web:hq", "hook:hq/github", "anon:deadbeef"} {
		if _, e := callToolText(t, sock, "issue_pairing_link", map[string]any{"jid": jid, "sender": jid}); e == "" {
			t.Errorf("issue_pairing_link(%q) was allowed", jid)
		}
	}
	if n := len(tokenItems(t, db)); n != 0 {
		t.Errorf("refused mints wrote %d token items", n)
	}
}

// Without the delegation the tool is neither callable nor visible — the mint is
// default-deny, like the other token verbs.
func TestPairingMint_DefaultDeny(t *testing.T) {
	db := memDB(t)
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "hq"}); err != nil {
		t.Fatal(err)
	}
	if _, err := routes.PutRouteRow(db.Store, core.Route{Match: "room=user/42", Target: "hq"}); err != nil {
		t.Fatal(err)
	}
	sock := serveRouteTokensMCP(t, db, "hq", "folder:hq", "https://x.test")

	if listToolNames(t, sock)["issue_pairing_link"] {
		t.Fatal("issue_pairing_link is visible to an undelegated folder")
	}

	// The delivery mints are a SEPARATE grant — holding them does not surface
	// the pairing mint.
	grantMCPTools(t, db, "hq", "issue_chat_link", "issue_webhook")
	sock2 := serveRouteTokensMCP(t, db, "hq", "folder:hq", "https://x.test")
	tools := listToolNames(t, sock2)
	if !tools["issue_chat_link"] {
		t.Fatal("issue_chat_link missing after delegation; fixture is wrong")
	}
	if tools["issue_pairing_link"] {
		t.Fatal("delegating the delivery mints surfaced issue_pairing_link")
	}
}

// F43: every live instance sets WEB_HOST to a BARE hostname (krons.fiu.wtf)
// while AUTH_BASE_URL carries the scheme, so the agent used to hand the user
// "krons.fiu.wtf/pair/<tok>" — Telegram autolinks that, WhatsApp and most
// clients do not, and a browser resolves it as a relative path. Both the
// pairing mint and the chat/webhook mints must emit a scheme.
func TestIssuedURLsCarrySchemeForBareWebHost(t *testing.T) {
	db := memDB(t)
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "hq"}); err != nil {
		t.Fatal(err)
	}
	if _, err := routes.PutRouteRow(db.Store, core.Route{Match: "room=user/42", Target: "hq"}); err != nil {
		t.Fatal(err)
	}
	grantMCPTools(t, db, "hq", "issue_pairing_link", "issue_chat_link", "issue_webhook")
	seedPairingInbound(t, db, "telegram:user/42", "telegram:user/42")
	sock := serveRouteTokensMCP(t, db, "hq", "folder:hq", "krons.fiu.wtf") // bare, as deployed

	pairURL, _ := issuePairing(t, sock, "telegram:user/42", "telegram:user/42")
	if !strings.HasPrefix(pairURL, "https://krons.fiu.wtf/pair/") {
		t.Fatalf("pairing url = %q, want an https:// prefix — a scheme-less link is not clickable", pairURL)
	}

	_, _, chatURL := issueToken(t, sock, "issue_chat_link", nil)
	if !strings.HasPrefix(chatURL, "https://krons.fiu.wtf/chat/") {
		t.Fatalf("chat url = %q, want an https:// prefix", chatURL)
	}

	_, _, hookURL := issueToken(t, sock, "issue_webhook", map[string]any{"source_label": "github"})
	if !strings.HasPrefix(hookURL, "https://krons.fiu.wtf/hook/") {
		t.Fatalf("hook url = %q, want an https:// prefix", hookURL)
	}
}

// A WEB_HOST that already carries a scheme is not double-schemed — the
// normaliser is idempotent, so an operator may configure either shape.
func TestIssuedURLsNotDoubleSchemed(t *testing.T) {
	db, sock := pairingFixture(t, "hq", "room=user/42") // fixture webHost = https://x.test
	url, _ := issuePairing(t, sock, "telegram:user/42", "telegram:user/42")
	if !strings.HasPrefix(url, "https://x.test/pair/") || strings.Count(url, "://") != 1 {
		t.Fatalf("url = %q, want exactly one scheme", url)
	}
	_ = db
}

// tokenItems reads every route_tokens item, both kinds. The digest is the
// coordinate and jid/owner_folder/kind are attributes, so a test asserting about
// a mint reads the whole partition — which is 43 items on the largest live
// instance and one or none here.
func tokenItems(t *testing.T, db *DB) []objstore.Item {
	t.Helper()
	items, err := db.Obj().Query(context.Background(), objstore.Query{
		Entity: schema.RouteTokens, Partition: schema.OwnerRoutd,
	})
	if err != nil {
		t.Fatalf("read route tokens: %v", err)
	}
	return items
}

func seedPairingInbound(t *testing.T, db *DB, chat, sender string) {
	t.Helper()
	if err := db.PutMessage(core.Message{
		ID: "inbound", ChatJID: chat, Sender: sender,
		Timestamp: time.Now(), Verb: "message",
	}); err != nil {
		t.Fatal(err)
	}
}

func TestPairingMintDiscordChatBindsExplicitSender(t *testing.T) {
	db, sock := pairingFixture(t, "hq", "room=dm/200")
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "rival"}); err != nil {
		t.Fatal(err)
	}
	if _, err := routes.PutRouteRow(db.Store, core.Route{Match: "room=dm/100", Target: "rival"}); err != nil {
		t.Fatal(err)
	}
	const sender = "discord:user/newest"
	seedPairingInbound(t, db, "discord:dm/100", sender)
	seedPairingInbound(t, db, "discord:dm/200", "discord:user/earlier")
	if err := db.PutMessage(core.Message{
		ID: "later", ChatJID: "discord:dm/200", Sender: sender,
		Timestamp: time.Now().Add(time.Second),
	}); err != nil {
		t.Fatal(err)
	}
	for i, row := range []core.Message{
		{ID: "bot", ChatJID: "discord:dm/200", Sender: "bot", BotMsg: true},
		{ID: "outbound", ChatJID: "discord:dm/200", Sender: "operator", FromMe: true},
	} {
		row.Timestamp = time.Now().Add(time.Duration(i+2) * time.Second)
		if err := db.PutMessage(row); err != nil {
			t.Fatal(err)
		}
	}
	for _, jid := range []string{"discord:dm/100", sender} {
		if _, e := callToolText(t, sock, "issue_pairing_link", map[string]any{"jid": jid, "sender": sender}); e == "" {
			t.Errorf("pairing accepted chat outside containment: %s", jid)
		}
	}
	url, got := issuePairing(t, sock, "discord:dm/200", sender)
	if got != "discord:dm/200" {
		t.Fatalf("response chat = %q", got)
	}
	if _, err := onboarding.RedeemPairing(db.Store, strings.TrimPrefix(url, "https://x.test/pair/"), "github:alice"); err != nil {
		t.Fatal(err)
	}
	if !hasEdge(db, sender, "github:alice") || hasEdge(db, "discord:dm/200", "github:alice") {
		t.Fatal("pairing did not bind the sender alone")
	}
	grantMCPTools(t, db, "hq", "unpair")
	unpairSock := serveMembershipMCP(t, db, "hq", "folder:hq")
	if _, e := callToolText(t, unpairSock, "unpair", map[string]any{
		"jid": "discord:dm/100", "sender": sender, "parent": "github:alice",
	}); e == "" {
		t.Fatal("unpair accepted chat outside containment")
	}
	if _, e := callToolText(t, unpairSock, "unpair", map[string]any{
		"jid": "discord:dm/200", "sender": sender, "parent": "github:alice",
	}); e != "" {
		t.Fatalf("unpair sender: %s", e)
	}
	if hasEdge(db, sender, "github:alice") {
		t.Fatal("sender edge survives unpair")
	}
}

func TestPairingMintRequiresInboundSender(t *testing.T) {
	db, sock := pairingFixture(t, "hq", "room=dm/200")
	if _, err := routes.PutRouteRow(db.Store, core.Route{Match: "room=user/999", Target: "hq"}); err != nil {
		t.Fatal(err)
	}
	for _, sender := range []string{"discord:dm/200", "discord:user/999"} {
		if _, e := callToolText(t, sock, "issue_pairing_link", map[string]any{"jid": sender, "sender": sender}); e == "" {
			t.Errorf("pairing accepted unattested sender %s", sender)
		}
		if err := acl.PutMembership(db.Store, sender, "github:alice", schema.PairingAddedBy); err != nil {
			t.Fatal(err)
		}
	}
	grantMCPTools(t, db, "hq", "unpair")
	unpairSock := serveMembershipMCP(t, db, "hq", "folder:hq")
	for _, sender := range []string{"discord:dm/200", "discord:user/999"} {
		if _, e := callToolText(t, unpairSock, "unpair", map[string]any{
			"jid": sender, "sender": sender, "parent": "github:alice",
		}); e == "" {
			t.Errorf("unpair accepted unattested sender %s", sender)
		}
		if !hasEdge(db, sender, "github:alice") {
			t.Errorf("refused unpair removed %s", sender)
		}
	}
}
