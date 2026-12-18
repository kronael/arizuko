package main

// OAuth / login surface (/auth/*), owned by authd (authd/README.md): the provider
// dance is the auth library's pure wrappers, and authd mints an ES256 access
// token plus a rotating refresh. proxyd mounts no /auth/* routes; it 302s
// unauthenticated callers here.

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"html/template"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/kronael/arizuko/audit"
	"github.com/kronael/arizuko/auth"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/theme"
)

// oauth carries everything the /auth/* handlers need.
type oauth struct {
	a      *Authd
	cfg    *core.Config
	state  []byte // CSRF state HMAC key (a CSRF token, not identity — stays symmetric)
	secure bool
	grants GrantsFetcher

	// dex is discovered on first use (dexProvider), never at mount.
	dexMu sync.Mutex
	dex   *oidc.Provider
}

// registerOAuth mounts /auth/* on mux, per configured provider (authd/README.md
// § OAuth routes), and only when AUTH_BASE_URL is set.
func (s *server) registerOAuth(mux *http.ServeMux, cfg *core.Config) {
	if cfg == nil || cfg.AuthBaseURL == "" {
		return
	}
	o := &oauth{
		a:      s.a,
		cfg:    cfg,
		state:  []byte(cfg.AuthSecret),
		secure: strings.HasPrefix(auth.AuthBaseURL(cfg), "https://"),
		grants: s.grants,
	}
	mux.HandleFunc("GET /auth/login", o.loginPage)
	mux.HandleFunc("POST /auth/logout", o.logout)
	mux.HandleFunc("GET /auth/me", o.me)

	if cfg.GoogleClientID != "" {
		mux.HandleFunc("GET /auth/google", o.redirect("google"))
		mux.HandleFunc("GET /auth/google/callback", o.googleCallback)
	}
	if cfg.GitHubClientID != "" {
		mux.HandleFunc("GET /auth/github", o.redirect("github"))
		mux.HandleFunc("GET /auth/github/callback", o.githubCallback)
	}
	if cfg.DiscordClientID != "" {
		mux.HandleFunc("GET /auth/discord", o.redirect("discord"))
		mux.HandleFunc("GET /auth/discord/callback", o.discordCallback)
	}
	if dexConfigured(cfg) {
		mux.HandleFunc("GET /auth/dex", o.redirect("dex"))
		mux.HandleFunc("GET /auth/dex/callback", o.dexCallback)
	}
}

func (o *oauth) loginPage(w http.ResponseWriter, r *http.Request) {
	var b strings.Builder
	errMsg := r.URL.Query().Get("error")
	if errMsg == "unauthorized" {
		b.WriteString(`<p class="banner-err">Not authorised — contact the operator to request access.</p>`)
	}
	b.WriteString(`<p class="sub">Sign in to continue</p>`)
	if o.cfg.GoogleClientID == "" && o.cfg.GitHubClientID == "" && o.cfg.DiscordClientID == "" && !dexConfigured(o.cfg) {
		b.WriteString(`<p class="banner-warn">No sign-in method is set up. The operator adds ` +
			`GOOGLE_CLIENT_ID, GITHUB_CLIENT_ID, DISCORD_CLIENT_ID or DEX_ISSUER with DEX_CLIENT_ID to the instance .env and restarts.</p>`)
	}
	if o.cfg.GoogleClientID != "" {
		b.WriteString(`<a class="oauth-btn" href="/auth/google">Sign in with Google</a>`)
	}
	if o.cfg.GitHubClientID != "" {
		b.WriteString(`<a class="oauth-btn" href="/auth/github">Sign in with GitHub</a>`)
	}
	if o.cfg.DiscordClientID != "" {
		b.WriteString(`<a class="oauth-btn" href="/auth/discord">Sign in with Discord</a>`)
	}
	if dexConfigured(o.cfg) {
		b.WriteString(`<a class="oauth-btn" href="/auth/dex">Sign in with Dex</a>`)
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = fmt.Fprint(w, theme.Page("Sign in", template.HTML(b.String())))
}

// redirect builds the provider authorize URL, writes the CSRF state + PKCE
// cookies, and 302s. ?intent=link carries the current sub for account linking.
// The return path rides ONE carrier, the signed StateIntent.Return, sourced
// from ?return= or the auth_return cookie proxyd drops; SafeReturn validates
// it before it enters the SIGNED state.
func (o *oauth) redirect(provider string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		base, err := o.authorizeURL(provider)
		if err != nil {
			slog.Error("identity provider unreachable", "provider", provider, "err", err)
			http.Error(w, "identity provider unavailable", http.StatusBadGateway)
			return
		}
		ret := o.consumeReturn(w, r)
		intent := auth.StateIntent{Return: ret}
		if r.URL.Query().Get("intent") == "link" {
			if from := o.bearerSub(r); from != "" {
				intent = auth.NewLinkIntent(from, ret)
			}
		}
		state := auth.SignState(o.state, intent)
		auth.WriteStateCookie(w, state, o.secure)
		challenge, err := auth.WritePKCE(w, o.secure)
		if err != nil {
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		dst := base +
			"&state=" + url.QueryEscape(state) +
			"&code_challenge=" + url.QueryEscape(challenge) +
			"&code_challenge_method=S256"
		http.Redirect(w, r, dst, http.StatusTemporaryRedirect)
	}
}

// authReturnCookie is the same-origin hand-off proxyd writes before bouncing a
// caller to /auth/login. proxyd's requireAuth is its ONLY writer (SECURITY.md):
// a backend that wrote one too would bounce a caller proxyd had already let
// through.
const authReturnCookie = "auth_return"

// consumeReturn reads the post-login destination — ?return= wins, else the
// auth_return cookie — validates it as a local path and clears the cookie.
// Returns "" when there is no safe destination.
func (o *oauth) consumeReturn(w http.ResponseWriter, r *http.Request) string {
	raw := r.URL.Query().Get("return")
	if raw == "" {
		if c, err := r.Cookie(authReturnCookie); err == nil {
			raw = c.Value
		}
	}
	if raw == "" {
		return ""
	}
	http.SetCookie(w, &http.Cookie{
		Name: authReturnCookie, Value: "", Path: "/",
		MaxAge: -1, HttpOnly: true, Secure: o.secure, SameSite: http.SameSiteLaxMode,
	})
	safe, ok := auth.SafeReturn(raw)
	if !ok {
		slog.Warn("discarding unsafe post-login return path", "return", raw)
		return ""
	}
	return safe
}

func (o *oauth) authorizeURL(provider string) (string, error) {
	cb := auth.AuthBaseURL(o.cfg) + "/auth/" + provider + "/callback"
	switch provider {
	case "google":
		return "https://accounts.google.com/o/oauth2/v2/auth?client_id=" +
			url.QueryEscape(o.cfg.GoogleClientID) + "&redirect_uri=" + url.QueryEscape(cb) +
			"&response_type=code&scope=openid%20email%20profile", nil
	case "github":
		return "https://github.com/login/oauth/authorize?client_id=" +
			url.QueryEscape(o.cfg.GitHubClientID) + "&redirect_uri=" + url.QueryEscape(cb) +
			"&scope=read:user", nil
	case "discord":
		return "https://discord.com/api/oauth2/authorize?client_id=" +
			url.QueryEscape(o.cfg.DiscordClientID) + "&redirect_uri=" + url.QueryEscape(cb) +
			"&response_type=code&scope=identify", nil
	case "dex":
		return o.dexAuthorizeURL(cb)
	}
	return "", nil
}

// callbackCode validates the CSRF state and pulls the code + PKCE verifier
// (shared callback prologue across providers).
func (o *oauth) callbackCode(w http.ResponseWriter, r *http.Request) (code, verifier string, intent auth.StateIntent, ok bool) {
	intent, ok = auth.VerifyState(o.state, r)
	if !ok {
		http.Error(w, "invalid state", http.StatusForbidden)
		return "", "", intent, false
	}
	code = r.URL.Query().Get("code")
	if code == "" {
		http.Error(w, "missing code", http.StatusBadRequest)
		return "", "", intent, false
	}
	return code, auth.ConsumePKCE(w, r, o.secure), intent, true
}

func (o *oauth) providerLogin(w http.ResponseWriter, r *http.Request, provider string,
	identify func(ctx context.Context, code, verifier string) (sub, name string, admitted bool, err error)) {
	code, verifier, intent, ok := o.callbackCode(w, r)
	if !ok {
		return
	}
	sub, name, admitted, err := identify(r.Context(), code, verifier)
	if err != nil {
		slog.Error("oauth login", "provider", provider, "err", err)
		http.Error(w, "oauth failed", http.StatusBadGateway)
		return
	}
	if !admitted {
		http.Redirect(w, r, "/auth/login?error=unauthorized", http.StatusTemporaryRedirect)
		return
	}
	o.dispatch(w, r, provider, sub, name, intent)
}

func (o *oauth) googleCallback(w http.ResponseWriter, r *http.Request) {
	o.providerLogin(w, r, "google", func(ctx context.Context, code, verifier string) (string, string, bool, error) {
		tok, err := auth.ExchangeGoogle(ctx, o.cfg, code, verifier)
		if err != nil {
			return "", "", false, err
		}
		sub, name, email, verified, err := auth.FetchGoogleUser(ctx, tok)
		allowed := o.cfg.GoogleAllowedEmails
		return sub, name, allowed == "" || verified && auth.MatchEmailAllowlist(email, allowed), err
	})
}

func (o *oauth) githubCallback(w http.ResponseWriter, r *http.Request) {
	o.providerLogin(w, r, "github", func(ctx context.Context, code, verifier string) (string, string, bool, error) {
		tok, err := auth.ExchangeGitHub(ctx, o.cfg, code, verifier)
		if err != nil {
			return "", "", false, err
		}
		sub, name, err := auth.FetchGitHubUser(ctx, tok)
		if err != nil {
			return "", "", false, err
		}
		org := o.cfg.GitHubAllowedOrg
		return sub, name, org == "" || auth.CheckGitHubOrgMember(ctx, tok, org, sub), nil
	})
}

func (o *oauth) discordCallback(w http.ResponseWriter, r *http.Request) {
	o.providerLogin(w, r, "discord", func(ctx context.Context, code, verifier string) (string, string, bool, error) {
		tok, err := auth.ExchangeDiscord(ctx, o.cfg, code, verifier)
		if err != nil {
			return "", "", false, err
		}
		sub, name, err := auth.FetchDiscordUser(ctx, tok)
		return sub, name, true, err
	})
}

// dispatch resolves the provider identity to a canonical authd user (creating
// or linking as needed) and issues an ES256 session. Alias resolution happens
// HERE, at mint (auth/README.md): `acl.principal` keys on provider subs, so a
// linked alias must mint the ACCOUNT's canonical sub or it is a principal
// with none of the account's grants; nothing downstream resolves. The three
// cases of authd/README.md linking, in order: explicit link, returning
// login, first login.
func (o *oauth) dispatch(w http.ResponseWriter, r *http.Request, provider, providerSub, name string, intent auth.StateIntent) {
	if providerSub == "" {
		http.Error(w, "oauth failed", http.StatusBadGateway)
		return
	}
	login := provider + ":" + providerSub
	canonical := login
	if intent.Intent == "link" && intent.LinkFrom != "" {
		canonical = intent.LinkFrom
	} else if owner, _, _, _, linked := o.a.st.OAuthIdentityForSub(login); linked {
		canonical = owner
	}
	if err := o.a.st.LinkOAuthIdentity(canonical, name, provider, providerSub); err != nil {
		// A link that targets an identity another account owns is refused: the
		// hard fail of authd/README.md, not a merge.
		slog.Error("oauth upsert user", "user", canonical, "login", login, "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	o.issueSession(w, r, canonical, login, intent.Return)
}

// issueSession snapshots scope from grants, mints the access JWT, starts a
// refresh family and delivers per Accept. sub is the account's canonical sub;
// login is the provider identity presented. They differ whenever a linked
// alias signs in.
func (o *oauth) issueSession(w http.ResponseWriter, r *http.Request, sub, login, returnTo string) {
	scope, folder, ok := o.snapshot(r.Context(), sub)
	if !ok {
		writeErr(w, http.StatusServiceUnavailable, "grants_unavailable", "grants backend unavailable")
		return
	}
	claimSub := "user:" + sub
	// One mint path: a single jti, the arz/folder claim and typ in one Sign.
	m, err := o.a.signMinted(auth.TokenClaims{Sub: claimSub, Typ: "user", Scope: scope}, folder, o.a.accessTTL)
	if err != nil {
		slog.Error("mint access", "sub", sub, "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	access := m.token
	// Store the BARE canonical sub (authd/README.md: the
	// user:/service: prefix lives ONLY in the JWT sub claim). Refresh re-adds
	// the prefix when it mints.
	refresh, err := o.a.IssueRefresh(sub, scope, "")
	if err != nil {
		slog.Error("issue refresh", "sub", sub, "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	exp := time.Now().Add(o.a.accessTTL).UTC().Format(time.RFC3339)

	// The subject is the ACCOUNT's canonical sub, so from here on nothing can
	// tell which provider login was presented; record it at the one point
	// that still knows both. Not a JWT claim: it would vanish on the first
	// refresh.
	audit.Emit(r.Context(), audit.Event{
		Category: audit.CategoryAuthN,
		Action:   "login",
		Actor:    claimSub,
		ActorSub: sub,
		Resource: login,
		Scope:    strings.Join(scope, ","),
		Surface:  audit.SurfaceGateway,
		Folder:   folder,
		Outcome:  audit.OutcomeOK,
	})

	if strings.Contains(r.Header.Get("Accept"), "application/json") {
		writeJSON(w, map[string]any{"token": access, "expires_at": exp, "refresh_token": refresh})
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: "refresh_token", Value: refresh, Path: "/",
		Expires: time.Now().Add(o.a.refreshTTL), HttpOnly: true,
		Secure: o.secure, SameSite: http.SameSiteLaxMode,
	})
	dest := "/"
	if len(scope) == 0 {
		dest = "/onboard"
	}
	if safe, ok := auth.SafeReturn(returnTo); ok {
		dest = safe
	}
	accessJS, _ := json.Marshal(access)
	destJS, _ := json.Marshal(dest)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = fmt.Fprintf(w, `<!DOCTYPE html><html><head><script>localStorage.setItem('jwt',%s);window.location=%s;</script></head><body></body></html>`,
		auth.JSSafe(accessJS), auth.JSSafe(destJS))
}

// snapshot resolves the login-time scope ceiling (authd/README.md): empty-scope when
// no grants fetcher is wired or the sub has no grants (→ /onboard);
// fail-closed (ok=false) only when the grants backend is down.
func (o *oauth) snapshot(ctx context.Context, bareSub string) (scope []string, folder string, ok bool) {
	if o.grants == nil {
		return nil, "", true
	}
	snap, err := o.grants.FetchGrants(ctx, bareSub)
	if err != nil {
		if err == ErrNoGrants {
			return nil, "", true
		}
		return nil, "", false
	}
	return snap.Scope, snap.Folder, true
}

// logout revokes the refresh token's family and clears the cookie.
func (o *oauth) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie("refresh_token"); err == nil && c.Value != "" {
		if row, found := o.a.st.RefreshTokenBySecret(c.Value); found {
			if _, err := o.a.st.RevokeFamily(row.Family); err != nil {
				slog.Error("logout did not revoke the refresh-token family; the session may still refresh",
					"family", row.Family, "err", err)
				writeErr(w, http.StatusInternalServerError, "revoke_failed", "logout failed")
				return
			}
		}
	}
	http.SetCookie(w, &http.Cookie{
		Name: "refresh_token", Value: "", Path: "/",
		MaxAge: -1, HttpOnly: true, Secure: o.secure, SameSite: http.SameSiteLaxMode,
	})
	http.Redirect(w, r, "/auth/login", http.StatusSeeOther)
}

// me returns the caller's own verified identity (bearer access JWT).
func (o *oauth) me(w http.ResponseWriter, r *http.Request) {
	sub, err := o.a.verifyHTTP(r)
	if err != nil {
		writeErr(w, http.StatusUnauthorized, "unauthorized", "valid bearer required")
		return
	}
	writeJSON(w, map[string]any{
		"sub":        sub.Sub,
		"scope":      sub.Scope,
		"folder":     sub.Extra["arz/folder"],
		"expires_at": sub.Expires.UTC().Format(time.RFC3339),
	})
}

// bearerSub returns the verified BARE sub of the request's bearer: its one
// consumer lands in auth_users, which stores the sub without the "user:"
// prefix. The raw claim forked the account and double-prefixed the next mint.
func (o *oauth) bearerSub(r *http.Request) string {
	if sub, err := o.a.verifyHTTP(r); err == nil {
		return bareSub(sub.Sub)
	}
	return ""
}
