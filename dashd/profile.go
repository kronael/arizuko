package main

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/kronael/arizuko/auth"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/acl"
	"github.com/kronael/arizuko/store/onboarding"
	"github.com/kronael/arizuko/store/schema"
)

// mirrors auth/routes.go — keep in sync.
var supportedProviders = []struct {
	prefix string
	label  string
	path   string
}{
	{"google:", "Google", "/auth/google"},
	{"github:", "GitHub", "/auth/github"},
	{"discord:", "Discord", "/auth/discord"},
	{"telegram:", "Telegram", "/auth/login"},
}

func (d *dash) handleProfile(w http.ResponseWriter, r *http.Request) {
	sub := reviewerSub(r)
	pageTopFor(w, r, "Profile")
	if sub == "" {
		_, _ = fmt.Fprint(w, htmlBanner("err", "no identity — sign in via proxyd to view your profile"))
		pageClose(w, r)
		return
	}
	// routd owns user_profiles; the page asks for the caller's display name
	// rather than reading the table (dashd/README.md, BUGS L142). A failure is silent by
	// design here — the name is decoration, and the page renders without it.
	var name string
	if ps, err := d.principalsViaRoutd(r.Context()); err == nil {
		for _, pr := range ps {
			if pr.Sub == sub {
				name = pr.Name
				break
			}
		}
	}
	_, _ = fmt.Fprint(w, `<p class="dim">Your account, and the logins and chat accounts that act as you.</p>`)
	identity := `<table>` + htmlDetail("Your account ID", `<code>`+esc(sub)+`</code>`)
	if name != "" {
		identity += htmlDetail("Name", esc(name))
	}
	_, _ = fmt.Fprint(w, identity+`</table>`)

	linked := d.logins(sub)
	rows := ""
	for _, login := range linked {
		rows += htmlDetail(accountLabel(login), `<code>`+esc(login)+`</code>`)
	}
	chatAccounts, err := pairedIdentities(d.routdStore(), sub)
	if err != nil {
		slog.Warn("profile: read chat accounts", "sub", sub, "err", err)
		_, _ = fmt.Fprint(w, htmlBanner("err", "the chat accounts linked to you could not be read"))
	}
	for _, id := range chatAccounts {
		rows += htmlDetail(accountLabel(id), `<code>`+esc(id)+`</code>
<form method="post" action="/dash/profile/unlink" onsubmit="return confirm('Unlink this chat account? It loses your access at once.')">
<input type="hidden" name="identity" value="`+esc(id)+`"><button type="submit" class="btn btn-secondary">Unlink</button></form>`)
	}
	_, _ = fmt.Fprint(w, htmlSection("Linked accounts", `<table>`+rows+`</table>`))

	providerLinks := ""
	for _, p := range supportedProviders {
		if slices.ContainsFunc(linked, func(login string) bool { return providerPrefix(login) == p.prefix }) {
			continue
		}
		providerLinks += fmt.Sprintf(
			`<a class="oauth-btn" href="%s?intent=link&return=%s">Link %s</a>`,
			esc(p.path), esc("/dash/profile/"), esc(p.label))
	}
	if providerLinks != "" {
		_, _ = fmt.Fprint(w, htmlSection("Add a login", `<div class="form-narrow">`+providerLinks+`</div>`))
	}
	_, _ = fmt.Fprint(w, htmlSection("Add a chat account",
		`<p>Send <code>/link</code> to the bot in a direct message, on WhatsApp, Telegram, Discord or any other chat app. `+
			`It answers with a link; open it in this browser.</p>`))

	_, _ = fmt.Fprint(w, htmlSection("API keys",
		`<p class="dim">Bring your own API keys (e.g. ANTHROPIC_API_KEY). They override the group's keys when the agent runs for you.</p>`+
			`<p><a class="btn btn-secondary" href="/dash/me/secrets">Manage API keys</a></p>`))

	pageClose(w, r)
}

func providerPrefix(sub string) string {
	if i := strings.Index(sub, ":"); i >= 0 {
		return sub[:i+1]
	}
	return ""
}

// logins are the logins of the caller's account, as authd holds them. Without an
// answer the page knows only the one the caller came with.
func (d *dash) logins(sub string) []string {
	if r := d.identityResolver(); r != nil {
		_, subs, ok, err := r.Resolve(sub)
		if err != nil {
			slog.Warn("profile: read logins", "sub", sub, "err", err)
		}
		if ok && len(subs) > 0 {
			return subs
		}
	}
	return []string{sub}
}

// pairedIdentities are the chat accounts that act as sub. A role or a manifest
// edge is no account of the person and stays out.
func pairedIdentities(s *store.Store, sub string) ([]string, error) {
	edges, err := acl.MemberEdges(s, sub)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range edges {
		if e.AddedBy == schema.PairingAddedBy {
			out = append(out, e.Child)
		}
	}
	return out, nil
}

// accountLabel names the platform of a login or a chat account.
func accountLabel(id string) string {
	platform := strings.TrimSuffix(providerPrefix(id), ":")
	if platform == "" {
		return "Account"
	}
	return strings.ToUpper(platform[:1]) + platform[1:]
}

// POST /dash/profile/unlink — drop one chat account from the caller's own
// account. It takes effect on that identity's next message.
func (d *dash) handleProfileUnlink(w http.ResponseWriter, r *http.Request) {
	sub, ok := requireUser(w, r)
	if !ok || !requireSameOrigin(w, r) {
		return
	}
	id := strings.TrimSpace(r.FormValue("identity"))
	s := d.routdStore()
	version, err := auth.CheckGrant(s, auth.Caller{Principal: sub}, auth.Ask{},
		auth.Mutation{Remove: true, Row: core.ACLRow{Principal: id, Scope: sub}, Parent: sub})
	if err == nil {
		err = onboarding.Unpair(s.AsUser(sub), id, sub, version)
	}
	switch {
	case errors.Is(err, auth.ErrGrantRefused):
		http.Error(w, "an operator set a limit on your account; ask an operator to unlink this chat", http.StatusForbidden)
		return
	case errors.Is(err, onboarding.ErrPairingUnavailable):
		http.Error(w, "not linked to you", http.StatusNotFound)
		return
	case errors.Is(err, objstore.ErrScopeMoved):
		http.Error(w, err.Error(), http.StatusConflict)
		return
	case err != nil:
		slog.Error("profile: unlink", "sub", sub, "identity", id, "err", err)
		http.Error(w, "unlink failed", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/dash/profile/", http.StatusSeeOther)
}
