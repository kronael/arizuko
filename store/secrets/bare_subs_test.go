package secrets

import (
	"testing"
)

// A key saved under the JWT subject moves to the bare sub; a key the person
// already has there is kept, and a second start changes nothing.
func TestMigrateBareSubs(t *testing.T) {
	s := openMemSealed(t)
	put := func(sub, key, value string) {
		t.Helper()
		if err := PutSecretRow(s, ScopeUser, sub, key, value); err != nil {
			t.Fatal(err)
		}
	}
	put("user:google:1", "OPENAI_API_KEY", "old")
	put("user:google:1", "GITHUB_TOKEN", "stale")
	put("google:1", "GITHUB_TOKEN", "current")
	for range 2 {
		if err := MigrateBareSubs(t.Context(), s); err != nil {
			t.Fatal(err)
		}
		for key, want := range map[string]string{"OPENAI_API_KEY": "old", "GITHUB_TOKEN": "current"} {
			if got, err := GetSecret(s, ScopeUser, "google:1", key); err != nil || got.Value != want {
				t.Errorf("%s = %q, %v; want %q", key, got.Value, err, want)
			}
		}
		if left, err := ListSecrets(s, ScopeUser, "user:google:1"); err != nil || len(left) != 0 {
			t.Errorf("rows left under the JWT subject: %v, %v", left, err)
		}
	}
}
