package secrets

import (
	"errors"
	"fmt"

	"github.com/kronael/arizuko/store"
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

// RefreshLogin stores the credential a CLI refreshed during a turn. It writes
// nothing when the user signed out or signed in again since the turn read `used`.
func RefreshLogin(s *store.Store, userSub, key, used, refreshed string) error {
	current, err := GetSecret(s, ScopeUser, userSub, key)
	if errors.Is(err, ErrSecretNotFound) || (err == nil && current.Value != used) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read the login %s of %s: %w", key, userSub, err)
	}
	return PutSecretRow(s, ScopeUser, userSub, key, refreshed)
}
