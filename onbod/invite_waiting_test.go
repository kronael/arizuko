package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/acl"
	"github.com/kronael/arizuko/store/chats"
	"github.com/kronael/arizuko/store/feeds"
	"github.com/kronael/arizuko/store/invites"
	"github.com/kronael/arizuko/store/onboarding"
	"github.com/kronael/arizuko/store/routes"
	"github.com/kronael/arizuko/store/schema"
)

// A group-style jid with a slash, which every path carrying it has to escape.
const (
	waitingJID    = "telegram:user/42"
	waitingSender = "telegram:42"
)

type inviteRig struct {
	t         *testing.T
	xdb, obdb *store.Store
	cfg       config
	mux       *http.ServeMux
}

func newInviteRig(t *testing.T) *inviteRig {
	t.Helper()
	xdb, obdb := migratedDB(t)
	t.Setenv("DATA_DIR", t.TempDir())
	seedAdmission(t, obdb, onboarding.OnboardingRow{JID: waitingJID, Sender: waitingSender, Status: "awaiting_message"})
	cfg := config{authBaseURL: "https://example.com"}
	return &inviteRig{t: t, xdb: xdb, obdb: obdb, cfg: cfg, mux: newOnbodMux(xdb, obdb, cfg, nil)}
}

func (g *inviteRig) serve(req *http.Request, sub string) *httptest.ResponseRecorder {
	req.Header.Set("X-User-Sub", sub)
	w := httptest.NewRecorder()
	g.mux.ServeHTTP(w, req)
	return w
}

// invite calls the operator action on the waiting chat.
func (g *inviteRig) invite(jid, targetGlob string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", "/v1/onboarding/"+url.PathEscape(jid)+"/invite",
		strings.NewReader(`{"target_glob":"`+targetGlob+`"}`))
	req.Header.Set("Content-Type", "application/json")
	return g.serve(req, "")
}

func (g *inviteRig) queued() []string {
	g.t.Helper()
	pending, err := feeds.PendingOutbound(g.t.Context(), g.xdb, time.Now().Add(time.Hour), 20)
	if err != nil {
		g.t.Fatal(err)
	}
	var out []string
	for _, p := range pending {
		if p.ChatJID == waitingJID {
			out = append(out, p.Content)
		}
	}
	return out
}

func (g *inviteRig) token() string {
	g.t.Helper()
	for _, text := range g.queued() {
		if _, token, ok := strings.Cut(text, "https://example.com/invite/"); ok {
			return token
		}
	}
	g.t.Fatalf("no invite link queued: %q", g.queued())
	return ""
}

func (g *inviteRig) targets() []string {
	g.t.Helper()
	table, err := routes.RouteTable(g.xdb)
	if err != nil {
		g.t.Fatal(err)
	}
	var out []string
	for _, r := range jidRoutes(table, waitingJID) {
		out = append(out, r.Target)
	}
	return out
}

func TestInviteWaitingChatEndToEnd(t *testing.T) {
	g := newInviteRig(t)
	// The person already has a world, and a gate that does not match them would
	// refuse a paired chat on the next tick.
	seedTenant(t, g.xdb, "oldworld", "google:alice")
	seedGateRow(t, g.obdb, "github:org=acme", 10, true)

	if w := g.invite(waitingJID, "/"); w.Code != http.StatusOK ||
		!strings.Contains(w.Body.String(), `"accept_url":"https://example.com/invite/`) {
		t.Fatalf("invite action: %d %s", w.Code, w.Body.String())
	}
	token := g.token()
	ref := schema.TokenRef(token)

	get := g.serve(httptest.NewRequest("GET", "/invite/"+token, nil), "google:alice")
	if get.Code != http.StatusOK || !strings.Contains(get.Body.String(), waitingSender) ||
		!strings.Contains(get.Body.String(), "able to act as you") {
		t.Fatalf("confirm page does not name the chat identity: %d %s", get.Code, get.Body.String())
	}
	if n := inviteUsed(t, g.obdb, ref); n != 0 || len(parents(t, g.xdb, waitingSender)) != 0 {
		t.Fatalf("GET wrote: used=%d", n)
	}

	if w := g.serve(acceptRequest(token), "google:alice"); w.Code != http.StatusSeeOther {
		t.Fatalf("accept: %d %s", w.Code, w.Body.String())
	}
	if got := parents(t, g.xdb, waitingSender); len(got) != 1 || got[0] != "google:alice" {
		t.Fatalf("pairing edge parents = %v", got)
	}
	if n := redemptionCount(t, g.obdb, "google:alice"); n != 1 {
		t.Fatalf("redemptions = %d, want 1", n)
	}
	pollOnboarding(g.xdb, g.obdb, g.cfg)
	if st := admissionStatus(t, g.obdb, waitingJID); st != schema.StatusApproved {
		t.Errorf("admission status = %q, want approved", st)
	}
	if n := len(g.queued()); n != 1 {
		t.Errorf("queued before the world exists: %q", g.queued())
	}

	page := g.serve(httptest.NewRequest("GET", "/onboard", nil), "google:alice")
	if !strings.Contains(page.Body.String(), "create_world") {
		t.Fatalf("no username form: %s", page.Body.String())
	}
	form := url.Values{"action": {"create_world"}, "username": {"newworld"}, "csrf": {"c"}}
	create := httptest.NewRequest("POST", "/onboard", strings.NewReader(form.Encode()))
	create.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	create.AddCookie(&http.Cookie{Name: csrfCookieName, Value: "c"})
	if w := g.serve(create, "google:alice"); w.Code != http.StatusSeeOther {
		t.Fatalf("create world: %d %s", w.Code, w.Body.String())
	}

	if got := g.targets(); len(got) != 1 || got[0] != "newworld" {
		t.Errorf("chat routes to %v, want [newworld]", got)
	}
	if got := g.queued(); len(got) != 2 || !strings.Contains(strings.Join(got, "\n"), "Workspace newworld is ready") {
		t.Errorf("queued = %q, want the link and the ready notice", got)
	}
	if e, live := chats.ReadEngagement(g.xdb, waitingJID, ""); live {
		t.Errorf("platform messages opened an engagement window: %+v", e)
	}
}

func TestJoinInviteToAWaitingChatRoutesOnAccept(t *testing.T) {
	g := newInviteRig(t)
	seedTenant(t, g.xdb, "acme", "google:alice")
	if w := g.invite(waitingJID, "acme"); w.Code != http.StatusOK {
		t.Fatalf("invite action: %d %s", w.Code, w.Body.String())
	}
	// An existing admin still accepts: the invite carries the chat.
	if w := g.serve(acceptRequest(g.token()), "google:alice"); w.Code != http.StatusSeeOther {
		t.Fatalf("accept: %d %s", w.Code, w.Body.String())
	}
	table, err := routes.RouteTable(g.xdb)
	if err != nil {
		t.Fatal(err)
	}
	if got := jidRoutes(table, waitingJID); len(got) != 1 || got[0].Target != "acme" || got[0].Match != "platform=telegram room=user/42" {
		t.Errorf("chat routes = %+v, want one to acme that names its platform", got)
	}
	if got := g.queued(); !strings.Contains(strings.Join(got, "\n"), "Workspace acme is ready") {
		t.Errorf("queued = %q", got)
	}
}

func TestInviteWaitingChatPairingConflictKeepsTheInvite(t *testing.T) {
	g := newInviteRig(t)
	seedMembership(t, g.xdb, waitingSender, "google:other", schema.PairingAddedBy)
	seedFolder(t, g.xdb, "acme")
	// A join grants before it pairs, so the refusal has to come first.
	if w := g.invite(waitingJID, "acme"); w.Code != http.StatusOK {
		t.Fatalf("invite action: %d %s", w.Code, w.Body.String())
	}
	token := g.token()
	if w := g.serve(acceptRequest(token), "google:alice"); w.Code != http.StatusConflict {
		t.Fatalf("accept: %d %s", w.Code, w.Body.String())
	}
	if n := inviteUsed(t, g.obdb, schema.TokenRef(token)); n != 0 {
		t.Errorf("used_count = %d, want 0", n)
	}
	if got := aclScopes(t, g.xdb, "google:alice"); len(got) != 0 {
		t.Errorf("a refused accept granted %v", got)
	}
}

// refusing fails every batch that writes entity.
type refusing struct {
	objstore.Store
	entity string
}

func (s refusing) GuardedBatch(ctx context.Context, checks []objstore.Check, writes []objstore.Write) (bool, error) {
	for _, w := range writes {
		if w.Entity == s.entity {
			return false, errors.New("store down")
		}
	}
	return s.Store.GuardedBatch(ctx, checks, writes)
}

func TestFailedPairingKeepsTheInvite(t *testing.T) {
	for _, target := range []string{"/", "acme"} {
		t.Run(target, func(t *testing.T) { failedPairingKeepsTheInvite(t, target) })
	}
}

func failedPairingKeepsTheInvite(t *testing.T, target string) {
	g := newInviteRig(t)
	seedTenant(t, g.xdb, "acme", "google:owner")
	if w := g.invite(waitingJID, target); w.Code != http.StatusOK {
		t.Fatalf("invite action: %d %s", w.Code, w.Body.String())
	}
	token := g.token()
	broken := store.NewOver(refusing{g.xdb.Obj(), schema.ACLMembership})
	mux := newOnbodMux(broken, g.obdb, g.cfg, nil)
	req := acceptRequest(token)
	req.Header.Set("X-User-Sub", "google:alice")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if w.Code != http.StatusInternalServerError {
		t.Fatalf("accept: %d %s", w.Code, w.Body.String())
	}
	if rows, err := acl.ListACL(g.xdb, "google:alice"); err != nil || len(rows) != 0 {
		t.Errorf("a person whose chat was not paired holds %+v (%v)", rows, err)
	}
	if n := inviteUsed(t, g.obdb, schema.TokenRef(token)); n != 0 {
		t.Errorf("used_count = %d, want 0", n)
	}
	if n := redemptionCount(t, g.obdb, "google:alice"); n != 0 {
		t.Errorf("redemptions = %d, want 0", n)
	}
	// An approval in their name would open the first-world path with no invite.
	if n, err := onboarding.ApprovedAdmissions(g.obdb, "google:alice"); err != nil || n != 0 {
		t.Errorf("approved admissions = %d (%v), want 0", n, err)
	}
	if w := g.serve(acceptRequest(token), "google:alice"); w.Code != http.StatusSeeOther {
		t.Errorf("retry: %d %s", w.Code, w.Body.String())
	}
}

func TestInviteActionRefusals(t *testing.T) {
	g := newInviteRig(t)
	if w := g.invite("telegram:user/nobody", "/"); w.Code != http.StatusNotFound {
		t.Errorf("unknown chat: %d %s", w.Code, w.Body.String())
	}

	down := newOnbodMux(store.NewOver(refusing{g.xdb.Obj(), schema.Messages}), g.obdb, g.cfg, nil)
	req := httptest.NewRequest("POST", "/v1/onboarding/"+url.PathEscape(waitingJID)+"/invite",
		strings.NewReader(`{"target_glob":"/"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	down.ServeHTTP(w, req)
	if w.Code != http.StatusBadGateway {
		t.Errorf("queue down: %d %s", w.Code, w.Body.String())
	}
	if n := countInvites(t, g.obdb); n != 0 {
		t.Errorf("%d invites stand with no link delivered", n)
	}

	if err := insertRoute(g.xdb, "room=user/42", "acme", "google:alice", routeViaPicker); err != nil {
		t.Fatal(err)
	}
	if w := g.invite(waitingJID, "/"); w.Code != http.StatusConflict {
		t.Errorf("routed chat: %d %s", w.Code, w.Body.String())
	}
}

// The dashboard form posts the same action, with the jid escaped into the path.
func TestDashInviteFormSendsTheLink(t *testing.T) {
	g := newInviteRig(t)
	page := g.serve(httptest.NewRequest("GET", "/dash/onbod/", nil), "google:op")
	action := "/dash/onbod/invite/" + url.PathEscape(waitingJID)
	if !strings.Contains(page.Body.String(), `action="`+action+`"`) {
		t.Fatalf("no invite form on the row: %s", page.Body.String())
	}
	if err := acl.PutACLRow(g.xdb, core.ACLRow{Principal: "google:op", Action: "admin", Scope: "**",
		Effect: "allow", GrantOption: true}); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("POST", action, strings.NewReader("target_glob=%2F"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if w := g.serve(req, "google:op"); w.Code != http.StatusSeeOther {
		t.Fatalf("form post: %d %s", w.Code, w.Body.String())
	}
	g.token()
}

func parents(t *testing.T, db *store.Store, child string) []string {
	t.Helper()
	edges, err := acl.ParentEdges(db, child)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range edges {
		out = append(out, e.Parent)
	}
	return out
}

func countInvites(t *testing.T, db *store.Store) int {
	t.Helper()
	n, err := invites.CountInvites(t.Context(), db)
	if err != nil {
		t.Fatal(err)
	}
	return n
}
