package routd

// Adapter URLs here are private IP literals, not compose service names.
// chanreg.Register resolves a hostname with an unbounded net.LookupIP
// (BUGS L121); against a resolver that cannot answer a compose name, each
// registration in these tests waited ~8s. An IP literal short-circuits before
// the resolver and exercises exactly the same registration path.

import (
	"net/http"
	"testing"

	"github.com/kronael/arizuko/chanreg"
	"github.com/kronael/arizuko/core"
	apiv1 "github.com/kronael/arizuko/routd/api/v1"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/routes"
)

// TestSenderSchemeGuard pins the ingress sender-ownership guard added in
// 3cb63410. A registered adapter may not assert another platform's identity,
// but "anon:" is exempt — route tokens (SECURITY.md) mint anon:<hash> for public web
// chat and webd holds a registry entry for "web:", so constraining it took the
// whole web-chat surface down on krons the first time the guard reached a
// deployed instance (2026-08-05, "adapter may not assert sender anon:f883d5fa").
// The adapter holds a folder-less service token: a folder-bound bearer sends
// only as its own sub (TestInboundDispatchIngressFolderBound).
func TestSenderSchemeGuard(t *testing.T) {
	authd := newStubAuthd(t)
	db, srv, _ := newVerifiedRoutd(t, authd)

	reg := chanreg.New()
	// byPrincipal is keyed on the presented principal, so the guard only has an
	// entry to consult when registration supplies one.
	if _, err := reg.RegisterWithOrigin("slakd", "http://10.0.0.12:8080",
		[]string{"slack:T1/"}, map[string]bool{"send_text": true},
		"", "service:slakd"); err != nil {
		t.Fatalf("register slakd: %v", err)
	}
	srv.SetChannelRegistry(reg)
	h := srv.Handler()

	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
		t.Fatalf("put group: %v", err)
	}
	if _, err := routes.PutRouteRow(db.Store, core.Route{Match: "platform=slack", Target: "demo"}); err != nil {
		t.Fatalf("add route: %v", err)
	}

	// webd forwards the sub proxyd verified; its entry owns only web:.
	if _, err := reg.RegisterWithOrigin("webd", "http://10.0.0.13:8080",
		[]string{"web:"}, map[string]bool{"send_text": true},
		"", "service:webd"); err != nil {
		t.Fatalf("register webd: %v", err)
	}

	slakTok := authd.mint(t, "service:slakd", "", "messages:write")
	webdTok := authd.mint(t, "service:webd", "", "messages:write")

	cases := []struct {
		name   string
		tok    string
		sender string
		jid    string
		want   int
	}{
		{"own scheme accepted", slakTok, "slack:U1", "web:demo", http.StatusOK},
		{"bare sender exempt", slakTok, "u1", "web:demo", http.StatusOK},
		{"anon sender exempt", slakTok, "anon:f883d5fa", "web:demo", http.StatusOK},
		{"foreign scheme rejected", slakTok, "telegram:user/42", "web:demo", http.StatusBadRequest},
		{"oauth sub rejected", slakTok, "google:1234567890", "web:demo", http.StatusBadRequest},
		{"webd names a google sub", webdTok, "google:123", "web:demo", http.StatusOK},
		{"webd names a discord sub", webdTok, "discord:9", "web:demo", http.StatusOK},
		{"a webhook label cannot claim a person", webdTok, "google:123", "hook:demo/github", http.StatusBadRequest},
		{"a bare webhook label passes", webdTok, "github", "hook:demo/github", http.StatusOK},
	}
	for i, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			in := apiv1.Message{
				ID:      "sd" + string(rune('a'+i)),
				ChatJID: c.jid,
				Sender:  c.sender,
				Content: "hi",
				Verb:    "message",
			}
			got := serveBearer(t, h, "POST", "/v1/messages", c.tok, in)
			if got.Code != c.want {
				t.Fatalf("sender %q: code=%d want %d (%s)",
					c.sender, got.Code, c.want, got.Body.String())
			}
		})
	}
}
