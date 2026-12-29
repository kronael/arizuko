package secrets

import (
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/storetest"
	"strings"
	"testing"
	"time"
)

// oauthStore builds a keyed Store over the secrets entity. The surrogate-OAuth
// half is four attributes secrets_oauth.go writes, so nothing has to be added
// beside the entity every opener already creates — and an entity opener rather
// than the frozen chain, so these run on both engines (entities_test.go).
func oauthStore(t *testing.T) *store.Store {
	t.Helper()
	s := storetest.OpenMem(t)
	s.SetSecretKeys([]byte("oauth-test-key"))
	return s
}

func TestPutOAuthSecret_RoundTripSealed(t *testing.T) {
	s := oauthStore(t)
	exp := time.Now().Add(time.Hour).UTC()
	if err := PutOAuthSecret(s, "github:alice", "GITHUB_TOKEN", "acc-tok", "github", "ref-tok", exp, "repo,read:user"); err != nil {
		t.Fatal(err)
	}

	// value + refresh_val sealed at rest (v2:), never plaintext.
	at := secretItem(t, s, ScopeUser, "github:alice", "GITHUB_TOKEN")
	rawVal, rawRef := at.Attrs[attrSecValue], at.Attrs[attrSecRefreshVal]
	if !strings.HasPrefix(rawVal, "v2:") || strings.Contains(rawVal, "acc-tok") {
		t.Errorf("value not sealed: %q", rawVal)
	}
	if !strings.HasPrefix(rawRef, "v2:") || strings.Contains(rawRef, "ref-tok") {
		t.Errorf("refresh_val not sealed: %q", rawRef)
	}

	rows, err := UserOAuthSecrets(s, "github:alice", []string{"GITHUB_TOKEN"})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(rows))
	}
	oa := rows[0]
	if oa.Value != "acc-tok" || oa.Refresh != "ref-tok" || oa.Provider != "github" || oa.Scope != "repo,read:user" {
		t.Errorf("decrypted row = %+v", oa)
	}
	if oa.ExpiresAt.IsZero() || oa.ExpiresAt.Sub(exp).Abs() > time.Second {
		t.Errorf("expires_at = %v, want ~%v", oa.ExpiresAt, exp)
	}

	// The BYOA read path (FolderSecretsResolvedForUser) sees the fresh value too.
	all, _, err := FolderSecretsResolvedForUser(s, "main", "github:alice")
	if err != nil {
		t.Fatal(err)
	}
	if all["GITHUB_TOKEN"] != "acc-tok" {
		t.Errorf("FolderSecretsResolvedForUser[GITHUB_TOKEN] = %q, want acc-tok", all["GITHUB_TOKEN"])
	}
}

func TestUserOAuthSecrets_SkipsPAT(t *testing.T) {
	s := oauthStore(t)
	// A pasted PAT (no provider) at the same key kind must not surface as OAuth.
	if err := PutSecretRow(s, ScopeUser, "github:bob", "OTHER_TOKEN", "pat-value"); err != nil {
		t.Fatal(err)
	}
	rows, err := UserOAuthSecrets(s, "github:bob", []string{"OTHER_TOKEN"})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 0 {
		t.Errorf("PAT row surfaced as OAuth: %+v", rows)
	}
}

func TestPutOAuthSecret_ReconnectClearsMetadata(t *testing.T) {
	s := oauthStore(t)
	if err := PutOAuthSecret(s, "github:alice", "GITHUB_TOKEN", "old", "github", "refresh", time.Unix(100, 0), "repo"); err != nil {
		t.Fatal(err)
	}
	if err := PutOAuthSecret(s, "github:alice", "GITHUB_TOKEN", "new", "github", "", time.Time{}, ""); err != nil {
		t.Fatal(err)
	}
	at := secretItem(t, s, ScopeUser, "github:alice", "GITHUB_TOKEN")
	for _, name := range []string{attrSecExpiresAt, attrSecScopeList} {
		if value, ok := at.Attrs[name]; ok {
			t.Errorf("reconnect retained %s=%q", name, value)
		}
	}
	rows, err := UserOAuthSecrets(s, "github:alice", []string{"GITHUB_TOKEN"})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Value != "new" || rows[0].Refresh != "" || !rows[0].ExpiresAt.IsZero() || rows[0].Scope != "" {
		t.Fatalf("reconnected credential = %+v", rows)
	}
}

func TestUpdateOAuthSecret_Reseals(t *testing.T) {
	s := oauthStore(t)
	if err := PutOAuthSecret(s, "github:alice", "GITHUB_TOKEN", "v1", "github", "r1", time.Now().Add(30*time.Second), "repo"); err != nil {
		t.Fatal(err)
	}
	newExp := time.Now().Add(2 * time.Hour).UTC()
	read := readOAuth(t, s)
	if err := UpdateOAuthSecret(s, "github:alice", read, "v2", "r2", newExp, "repo"); err != nil {
		t.Fatal(err)
	}
	rows, _ := UserOAuthSecrets(s, "github:alice", []string{"GITHUB_TOKEN"})
	if len(rows) != 1 || rows[0].Value != "v2" || rows[0].Refresh != "r2" {
		t.Fatalf("after update = %+v", rows)
	}
	if rows[0].ExpiresAt.Sub(newExp).Abs() > time.Second {
		t.Errorf("expires_at not updated: %v", rows[0].ExpiresAt)
	}

	// The row moved on since `read`: a late writer changes nothing.
	if err := UpdateOAuthSecret(s, "github:alice", read, "v3", "r3", newExp, "repo"); err != ErrSecretChanged {
		t.Errorf("update from a stale read = %v, want ErrSecretChanged", err)
	}
	if err := ClearOAuthSecret(s, "github:alice", read); err != ErrSecretChanged {
		t.Errorf("clear from a stale read = %v, want ErrSecretChanged", err)
	}
	if now := readOAuth(t, s); now.Value != "v2" || now.Refresh != "r2" {
		t.Errorf("a stale write landed: %+v", now)
	}

	// Writing a removed row is a refusal, not a silent insert.
	read = readOAuth(t, s)
	if err := DeleteSecretRow(s, ScopeUser, "github:alice", "GITHUB_TOKEN"); err != nil {
		t.Fatal(err)
	}
	if err := UpdateOAuthSecret(s, "github:alice", read, "x", "y", newExp, ""); err != ErrSecretChanged {
		t.Errorf("update of a removed row = %v, want ErrSecretChanged", err)
	}
}

func readOAuth(t *testing.T, s *store.Store) OAuthSecret {
	t.Helper()
	rows, err := UserOAuthSecrets(s, "github:alice", []string{"GITHUB_TOKEN"})
	if err != nil || len(rows) != 1 {
		t.Fatalf("read oauth row: %d rows, %v", len(rows), err)
	}
	return rows[0]
}

func TestClearOAuthSecret_NullsExpiryAndRefresh(t *testing.T) {
	s := oauthStore(t)
	if err := PutOAuthSecret(s, "github:alice", "GITHUB_TOKEN", "acc", "github", "ref", time.Now().Add(30*time.Second), "repo"); err != nil {
		t.Fatal(err)
	}
	if err := ClearOAuthSecret(s, "github:alice", readOAuth(t, s)); err != nil {
		t.Fatal(err)
	}
	// Absent is the only null this model has: the clear TAKES both attributes
	// away rather than writing an empty one a presence test would still find.
	at := secretItem(t, s, ScopeUser, "github:alice", "GITHUB_TOKEN")
	exp, expSet := at.Attrs[attrSecExpiresAt]
	ref, refSet := at.Attrs[attrSecRefreshVal]
	if expSet || refSet {
		t.Errorf("expires_at/refresh_val not cleared: exp=%q ref=%q", exp, ref)
	}
	// The row (value+provider) survives so the UI can show a reconnect prompt.
	conns, _ := ListUserConnections(s, "github:alice")
	if len(conns) != 1 || conns[0].Provider != "github" {
		t.Errorf("connection row should survive clear: %+v", conns)
	}
}

// TestSetSecretKeepsTheOAuthHalfItDoesNotName is the trap a review nearly
// shipped, at the call site rather than in the driver.
//
// A secrets item has TWO writers. secrets_oauth.go owns `provider`,
// `refresh_val`, `expires_at` and `scope_list`; SetSecret owns `value` and
// `created_at` and names neither of the other four. A Put here replaces the
// whole item, so an operator pasting a PAT over a surrogate-OAuth credential
// would silently strip the refresh token the broker renews with — and the
// failure surfaces hours later as a login that cannot refresh, nowhere near the
// write that caused it.
func TestSetSecretKeepsTheOAuthHalfItDoesNotName(t *testing.T) {
	s := oauthStore(t)
	exp := time.Now().Add(time.Hour).UTC()
	if err := PutOAuthSecret(s, "github:alice", "GITHUB_TOKEN", "acc-tok", "github", "ref-tok", exp, "repo,read:user"); err != nil {
		t.Fatalf("seed the surrogate-OAuth half: %v", err)
	}

	if err := SetSecret(s, ScopeUser, "github:alice", "GITHUB_TOKEN", "pasted"); err != nil {
		t.Fatalf("SetSecret over the OAuth row: %v", err)
	}

	rows, err := UserOAuthSecrets(s, "github:alice", []string{"GITHUB_TOKEN"})
	if err != nil {
		t.Fatalf("read the OAuth half back: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("the OAuth half reads back as %d rows, want 1: SetSecret named neither "+
			"`provider` nor `refresh_val`, so a whole-item replace took the row out of its "+
			"own projection", len(rows))
	}
	if rows[0].Refresh != "ref-tok" {
		t.Errorf("refresh_val is %q, want ref-tok: the metadata writer does not own it, and "+
			"the broker renews with it", rows[0].Refresh)
	}
	if rows[0].Scope != "repo,read:user" {
		t.Errorf("scope_list is %q, want repo,read:user", rows[0].Scope)
	}
	if rows[0].ExpiresAt.Sub(exp).Abs() > time.Second {
		t.Errorf("expires_at is %v, want %v", rows[0].ExpiresAt, exp)
	}
	// And the half SetSecret DOES own moved.
	got, err := GetSecret(s, ScopeUser, "github:alice", "GITHUB_TOKEN")
	if err != nil {
		t.Fatalf("GetSecret: %v", err)
	}
	if got.Value != "pasted" {
		t.Errorf("value is %q, want the pasted one", got.Value)
	}
}
