package main

// OIDC login, authd/README.md: Google or Dex authenticates, authd maps the ID token to a principal.

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/kronael/arizuko/auth"
	"github.com/kronael/arizuko/core"
)

const googleIssuer = "https://accounts.google.com"

// federated:id puts the upstream connector id + user id on the ID token.
const dexScope = "openid profile email federated:id"

var oidcHTTP = &http.Client{Timeout: 15 * time.Second}

type oidcIssuer struct {
	mu       sync.Mutex
	provider *oidc.Provider
}

// Discovery on first use: authd boots with an issuer down (no depends_on).
// The request runs outside the lock, so a hung issuer queues no sign-in behind another.
func (i *oidcIssuer) discover(url string) (*oidc.Provider, error) {
	i.mu.Lock()
	known := i.provider
	i.mu.Unlock()
	if known != nil {
		return known, nil
	}
	// The key set refetches JWKS for authd's lifetime, not a request's.
	p, err := oidc.NewProvider(oidc.ClientContext(context.Background(), oidcHTTP), url)
	if err != nil {
		return nil, err
	}
	i.mu.Lock()
	i.provider = p
	i.mu.Unlock()
	return p, nil
}

func dexConfigured(cfg *core.Config) bool {
	return cfg.DexIssuer != "" && cfg.DexClientID != ""
}

func (o *oauth) oidcClient(name string) (*oauth2.Config, *oidc.Provider, error) {
	issuer, url := &o.google, googleIssuer
	conf := &oauth2.Config{
		ClientID: o.cfg.GoogleClientID, ClientSecret: o.cfg.GoogleSecret,
		Scopes: []string{oidc.ScopeOpenID, "email", "profile"},
	}
	if name == "dex" {
		issuer, url = &o.dex, o.cfg.DexIssuer
		conf = &oauth2.Config{
			ClientID: o.cfg.DexClientID, ClientSecret: o.cfg.DexSecret,
			Scopes: strings.Fields(dexScope),
		}
	}
	p, err := issuer.discover(url)
	if err != nil {
		return nil, nil, fmt.Errorf("%s discovery: %w", name, err)
	}
	conf.Endpoint = p.Endpoint()
	conf.Endpoint.AuthStyle = oauth2.AuthStyleInParams
	conf.RedirectURL = auth.AuthBaseURL(o.cfg) + "/auth/" + name + "/callback"
	return conf, p, nil
}

type emailClaims struct {
	Email    string `json:"email"`
	Verified bool   `json:"email_verified"`
}

func (o *oauth) admits(c emailClaims) bool {
	allowed := o.cfg.GoogleAllowedEmails
	return allowed == "" || c.Verified && auth.MatchEmailAllowlist(c.Email, allowed)
}

func oidcNonce(state string) string {
	sum := sha256.Sum256([]byte(state))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// oidcIDToken redeems the callback's code and verifies the ID token is for this sign-in.
func (o *oauth) oidcIDToken(r *http.Request, name, code, verifier string) (*oidc.IDToken, error) {
	conf, p, err := o.oidcClient(name)
	if err != nil {
		return nil, err
	}
	ctx := oidc.ClientContext(r.Context(), oidcHTTP)
	tok, err := conf.Exchange(ctx, code, oauth2.VerifierOption(verifier))
	if err != nil {
		return nil, fmt.Errorf("%s token: %w", name, err)
	}
	raw, _ := tok.Extra("id_token").(string)
	idToken, err := p.Verifier(&oidc.Config{ClientID: conf.ClientID}).Verify(ctx, raw)
	if err != nil {
		return nil, fmt.Errorf("%s id_token: %w", name, err)
	}
	if idToken.Nonce != oidcNonce(r.URL.Query().Get("state")) {
		return nil, errors.New(name + " id_token: nonce mismatch")
	}
	return idToken, nil
}

// The connector id is the principal namespace: "discord" mints "discord:<id>" like the native callback.
func (o *oauth) dexCallback(w http.ResponseWriter, r *http.Request) {
	code, verifier, intent, ok := o.callbackCode(w, r)
	if !ok {
		return
	}
	var claims struct {
		emailClaims
		Name              string `json:"name"`
		PreferredUsername string `json:"preferred_username"`
		Federated         struct {
			ConnectorID string `json:"connector_id"`
			UserID      string `json:"user_id"`
		} `json:"federated_claims"`
	}
	idToken, err := o.oidcIDToken(r, "dex", code, verifier)
	if err == nil {
		err = idToken.Claims(&claims)
	}
	if err == nil && (claims.Federated.ConnectorID == "" || claims.Federated.UserID == "") {
		err = fmt.Errorf("dex id_token: no federated_claims (scope %q not honoured)", dexScope)
	}
	if err != nil {
		slog.Error("dex login", "err", err)
		http.Error(w, "oauth failed", http.StatusBadGateway)
		return
	}
	if !o.admits(claims.emailClaims) {
		http.Redirect(w, r, "/auth/login?error=unauthorized", http.StatusTemporaryRedirect)
		return
	}
	name := claims.Name
	if name == "" {
		name = claims.PreferredUsername
	}
	o.dispatch(w, r, claims.Federated.ConnectorID, claims.Federated.UserID, name, intent)
}
