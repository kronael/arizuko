package secrets

import (
	"context"
	"fmt"
	"slices"

	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/schema"
)

// Login is a model service a person signs in to with the vendor's own CLI.
// ant/src/login-adapters.ts holds the CLI of each Service.
type Login struct {
	Service string
	// Key names the user secret that holds the credential.
	Key string
	// Replaces are the operator's model keys the CLI would read before this login.
	Replaces []string
	// Hosts are what a turn that carries the login must reach.
	Hosts []string
}

var Logins = []Login{
	{
		Service: "claude", Key: "CLAUDE_CODE_OAUTH_TOKEN",
		Replaces: []string{"ANTHROPIC_API_KEY", "ANTHROPIC_OAUTH_TOKEN"},
		Hosts:    []string{"api.anthropic.com"},
	},
	{
		Service: "codex", Key: "CODEX_AUTH_JSON",
		Replaces: []string{"OPENAI_API_KEY", "CODEX_API_KEY"},
		Hosts:    []string{"chatgpt.com", "auth.openai.com"},
	},
	{
		Service: "agy", Key: "AGY_AUTH_JSON",
		Hosts: []string{
			"oauth2.googleapis.com", "www.googleapis.com",
			"aicode.googleapis.com", "cloudcode-pa.googleapis.com", "daily-cloudcode-pa.googleapis.com",
		},
	},
}

func LoginOf(service string) (Login, bool) {
	for _, login := range Logins {
		if login.Service == service {
			return login, true
		}
	}
	return Login{}, false
}

// IsModelKey reports whether key is a model credential: a person's or the
// operator's, never a folder's.
func IsModelKey(key string) bool {
	if _, ok := EnvProfileKeys[key]; ok {
		return true
	}
	return slices.ContainsFunc(Logins, func(login Login) bool { return login.Key == key })
}

// RefreshLogin stores the credential a CLI refreshed during a turn. It writes
// nothing when the user signed out or signed in again since the turn read `used`.
func RefreshLogin(s *store.Store, userSub, key, used, refreshed string) error {
	ctx := context.Background()
	coordinate, err := secretKey(ScopeUser, userSub, key)
	if err != nil {
		return err
	}
	items, err := s.Obj().Query(ctx, objstore.Query{
		Entity: schema.Secrets, Partition: schema.OwnerRoutd,
		Key: objstore.KeyPredicate{Op: objstore.ExactKey, Value: coordinate.Sort},
	})
	if err != nil {
		return fmt.Errorf("read the login %s of %s: %w", key, userSub, err)
	}
	if len(items) == 0 {
		return nil
	}
	sealed := items[0].Attrs[attrSecValue]
	current, err := s.Open(sealed)
	if err != nil {
		return fmt.Errorf("open the login %s of %s: %w", key, userSub, err)
	}
	if current != used {
		return nil
	}
	owned, err := sealedAttrs(s, refreshed)
	if err != nil {
		return err
	}
	// refused: the row changed since the read above, and the newer login stays
	_, err = s.TryWriteEntities(ctx, nil, objstore.Write{
		Op: objstore.Update, Entity: schema.Secrets, Key: coordinate, Attrs: owned,
		Cond: objstore.Cond{Where: []objstore.Cmp{{Attr: attrSecValue, Op: objstore.Eq, Value: sealed}}},
	})
	return err
}
