package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/kronael/arizuko/auth"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/tests/testutils"
)

// proxyd reads routd's `acl` directly, per request, instead of calling routd's
// HTTP face. proxyd/README.md decides that stays. This test
// pins the property the decision rests on, so the rejected design fails a test
// instead of passing review. (`route_tokens` was the other hot-path read;
// That resolution lives in webd now, webd/README.md.)

// A grant revoked in `acl` is denied on the very next request, even though the
// caller's still-valid JWT carries the folder in its login-time Scope claim.
//
// This is the whole of the trade-off proxyd/README.md
// weighed: swapping the per-request `auth.UserScopes(s.stRoutd, …)` read for
// `sub.Scope` would serve this request from the token's stale snapshot and
// return 200, leaving a revoked grant live until the token refreshes
// (accessTTL, 15 minutes).
func TestGroupsForSub_RevokedGrantDeniedDespiteTokenScope(t *testing.T) {
	st := testutils.NewRoutdStore(t)
	if err := store.CreateUserProfile(st, "local:dave", "dave", "Dave"); err != nil {
		t.Fatal(err)
	}
	row := core.ACLRow{Principal: "local:dave", Action: "*", Scope: "workspace-z", Effect: "allow"}
	if err := store.PutACLRow(st, row); err != nil {
		t.Fatal(err)
	}

	s, up, k := davES256Server(t, st)
	defer up.Close()

	// Minted while the grant was live: authd snapshots the scope list into
	// the token (authd/oauth.go issueSession -> TokenClaims{Scope: scope}).
	tok, err := k.Sign(auth.TokenClaims{
		Sub: "local:dave", Typ: "user", Scope: []string{"workspace-z"},
	}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}

	// Operator revokes. The token is untouched and still valid.
	if err := store.RemoveACLRow(st, row, ""); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest("GET", "/dav/workspace-z/file.txt", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	w := httptest.NewRecorder()
	s.route(w, req)

	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403: the acl row is gone, so the revocation "+
			"must bite now. A 200 means groups came from the token's stale Scope "+
			"claim, not from routd.db (proxyd/README.md hot-path exception)", w.Code)
	}
}
