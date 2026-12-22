package main

import (
	"context"
	"testing"
	"time"

	"github.com/kronael/arizuko/auth"
)

// callerToken mints a parent token with the given scope + folder, the way a
// real bearer arrives.
func callerToken(t *testing.T, a *Authd, sub string, scope []string, folder string) string {
	t.Helper()
	k, err := a.activeKey()
	if err != nil {
		t.Fatal(err)
	}
	c := auth.TokenClaims{Sub: sub, Typ: "user", Scope: scope}
	if folder != "" {
		c.Extra = map[string]string{"arz/folder": folder}
	}
	tok, err := k.Sign(c, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

// fakeGrants is an in-memory GrantsFetcher keyed by BARE sub; absent → no grants.
type fakeGrants map[string]GrantsSnapshot

func (f fakeGrants) FetchGrants(_ context.Context, bareSub string) (GrantsSnapshot, error) {
	if snap, ok := f[bareSub]; ok {
		return snap, nil
	}
	return GrantsSnapshot{}, ErrNoGrants
}
