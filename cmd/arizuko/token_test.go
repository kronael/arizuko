package main

import (
	"context"
	"crypto/ecdsa"
	"encoding/base64"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kronael/arizuko/auth"
	"github.com/kronael/arizuko/authd/authstore"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/groupfolder"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/schema"
)

// TestMintBearer mints against a fixture store holding the key the way authd
// installs it, and verifies the token with the key's public half — the exact
// offline-verify path routd runs on /v1/messages.
func TestMintBearer(t *testing.T) {
	storeDir := t.TempDir()
	key, err := auth.NewSigningKey("test-kid")
	if err != nil {
		t.Fatal(err)
	}
	seedAuthDB(t, storeDir, key)

	tok, exp, err := mintBearer("eval", "user:cli", "", []string{"messages:write", "messages:read"}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if !exp.After(time.Now().Add(50 * time.Minute)) {
		t.Errorf("expiry %v not ~1h out", exp)
	}

	ks := auth.NewKeySet(map[string]*ecdsa.PublicKey{"test-kid": &key.Priv.PublicKey})
	s, err := auth.VerifyToken(tok, ks)
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if s.Sub != "user:cli" || s.Typ != "user" {
		t.Errorf("sub=%q typ=%q", s.Sub, s.Typ)
	}
	if !reflect.DeepEqual(s.Scope, []string{"messages:write", "messages:read"}) {
		t.Errorf("scope = %v", s.Scope)
	}
	if s.Extra["arz/folder"] != "eval" {
		t.Errorf("folder claim = %q", s.Extra["arz/folder"])
	}
}

// The claim is read from the payload, not through the verifier: arizuko's
// verifier refuses a token that names an audience.
func TestMintBearerAudience(t *testing.T) {
	storeDir := t.TempDir()
	key, err := auth.NewSigningKey("test-kid")
	if err != nil {
		t.Fatal(err)
	}
	seedAuthDB(t, storeDir, key)

	for aud, want := range map[string]string{"hive.test": "hive.test", "": ""} {
		tok, _, err := mintBearer("eval", "user:cli", aud, []string{"jobs:write"}, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := base64.RawURLEncoding.DecodeString(strings.Split(tok, ".")[1])
		if err != nil {
			t.Fatal(err)
		}
		var c map[string]any
		if err := json.Unmarshal(raw, &c); err != nil {
			t.Fatal(err)
		}
		got, _ := c["aud"].(string)
		if _, present := c["aud"]; got != want || present != (want != "") {
			t.Errorf("aud %q: claim = %v (present %v), want %q", aud, c["aud"], present, want)
		}
	}
}

func TestMintBearerNoActiveKey(t *testing.T) {
	dropAuthd(t)
	openAuthStore(t)
	if _, _, err := mintBearer("eval", "user:cli", "", []string{"messages:read"}, time.Hour); err == nil {
		t.Fatal("expected error with no active key")
	}
}

// openAuthStore prepares authd's entities at the SAME path production uses —
// store.OwnerDriver, not a hand-built path. A fixture that built `storeDir/auth.db`
// agreed with a mintBearer looking at the same pre-resreg/README.md flat path, so it
// passed while `arizuko token issue bearer` was broken on every live instance.
func openAuthStore(t *testing.T) *authstore.Store {
	t.Helper()
	d, err := store.Handle(schema.OwnerAuthd)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx := context.Background()
		for _, entity := range authstore.Entities {
			_ = d.DropEntity(ctx, entity)
		}
	})
	for _, entity := range authstore.Entities {
		if err := d.CreateEntity(t.Context(), entity); err != nil {
			t.Fatalf("make %s: %v", entity, err)
		}
	}
	return authstore.New(d)
}

// seedAuthDB installs one signing key the way authd installs it: through
// authstore, which owns the item shape. A fixture that wrote its own shape
// would prove nothing about the key mintBearer reads.
func seedAuthDB(t *testing.T, storeDir string, key *auth.SigningKey) {
	t.Helper()
	if err := openAuthStore(t).RotateActiveKey(key, time.Now()); err != nil {
		t.Fatalf("install the signing key: %v", err)
	}
}

// TestTokenLandsInRoutdDB proves `arizuko token issue`/`revoke` write
// route_tokens into routd's own tables — their owner, the ones routd resolves
// a /chat or /hook URL against.
func TestTokenLandsInRoutdDB(t *testing.T) {
	s := routdStore(t)
	if err := groups.PutGroupRow(s, core.Group{Folder: "main", AddedAt: time.Now()}); err != nil {
		t.Fatalf("seed group: %v", err)
	}
	tokenIssue(s, []string{"chat", "main"})

	// The jid is an ATTRIBUTE — the coordinate is the digest — so the match reads
	// it off the item rather than out of the key.
	jidIsWebMain := func(it objstore.Item) bool { return it.Attrs["jid"] == "web:main" }
	if n := countItems(t, s, schema.RouteTokens, jidIsWebMain); n != 1 {
		t.Errorf("route_tokens = %d, want 1", n)
	}

	s2 := s
	tokenRevoke(s2, []string{"web:main"})
	s2.Close()
	if n := countItems(t, s, schema.RouteTokens, jidIsWebMain); n != 0 {
		t.Errorf("routd.db route_tokens after revoke = %d, want 0", n)
	}
}

func TestJidFolder(t *testing.T) {
	cases := []struct {
		jid  string
		want string
	}{
		{"web:solo", "solo"},
		{"web:acme/eng", "acme/eng"},                         // multi-segment folder
		{"web:acme/eng/submissions", "acme/eng/submissions"}, // whole rest; suffix needs explicit owner_folder
		{"web:", ""},
		{"hook:solo/gh-webhook", "solo"},
		{"hook:acme/eng/gh-webhook", "acme/eng"},
		{"hook:solo", "solo"}, // no source segment
		{"telegram:foo", ""},  // unrecognised prefix
		{"", ""},
	}
	for _, c := range cases {
		if got := groupfolder.JidFolder(c.jid); got != c.want {
			t.Errorf("JidFolder(%q) = %q, want %q", c.jid, got, c.want)
		}
	}
}

// dropAuthd empties authd's tables, for the body whose subject is what happens
// when they hold no key.
func dropAuthd(t *testing.T) {
	t.Helper()
	d, err := store.Handle(schema.OwnerAuthd)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, entity := range authstore.Entities {
		_ = d.DropEntity(ctx, entity)
	}
}
