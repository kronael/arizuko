package routd

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/kronael/arizuko/auth/surrogate"
	"github.com/kronael/arizuko/store/secrets"
)

// nearExpiryWindow is the lead time before an OAuth access token's expiry at
// which the broker refreshes it (SECURITY.md: refresh when expires_at−now < 60s).
const nearExpiryWindow = 60 * time.Second

// refreshOAuth refreshes user-scoped surrogate-OAuth rows among `required`,
// writing the fresh token into `out` and the DB. A "reconnect" error names the
// keys whose refresh_token the provider rejected (row nulled, key dropped); a
// transient failure keeps the stale token. force=false is the PROACTIVE half
// (SECURITY.md): only a row within nearExpiryWindow of expiry. force=true is the
// REACTIVE half behind a 401: every OAuth row regardless of expires_at, because
// an optimistic expires_in leaves the stored expiry looking healthy while the
// token is already dead.
func (d *DB) refreshOAuth(userSub string, required []string, out map[string]string, force bool) error {
	rows, err := secrets.UserOAuthSecrets(d.Store, userSub, required)
	if err != nil {
		slog.Warn("surrogate: read oauth rows", "sub", userSub, "err", err)
		return nil // best-effort: don't fail the connector call on a read error
	}
	var reconnect []string
	for _, oa := range rows {
		if !force && (oa.ExpiresAt.IsZero() || time.Until(oa.ExpiresAt) >= nearExpiryWindow) {
			out[oa.Key] = oa.Value // fresh; ensure the user-scoped value wins
			continue
		}
		tok, rerr := d.surrogate.Refresh(context.Background(), oa.Provider, oa.Refresh)
		if rerr != nil {
			if errors.Is(rerr, surrogate.ErrReconnect) {
				cerr := secrets.ClearOAuthSecret(d.Store, userSub, oa)
				if errors.Is(cerr, secrets.ErrSecretChanged) {
					slog.Warn("surrogate: rejected token was replaced meanwhile; keeping the new one",
						"sub", userSub, "key", oa.Key, "err", cerr)
					d.keepReconnected(userSub, oa.Key, out)
					continue
				}
				if cerr != nil {
					slog.Warn("surrogate: clear revoked row", "sub", userSub, "key", oa.Key, "err", cerr)
				}
				delete(out, oa.Key)
				reconnect = append(reconnect, oa.Key)
				continue
			}
			if errors.Is(rerr, surrogate.ErrNotConfigured) {
				// Permanent: the provider left the registry or lost its client creds;
				// a retry cannot clear it, so it must not read as a network blip. The
				// credential works until it expires, so keep it.
				slog.Error("surrogate: provider misconfigured; refresh can never succeed until an operator fixes it",
					"sub", userSub, "key", oa.Key, "provider", oa.Provider, "err", rerr)
				continue
			}
			slog.Warn("surrogate: transient refresh failure; using stale token",
				"sub", userSub, "key", oa.Key, "provider", oa.Provider, "err", rerr)
			continue
		}
		uerr := secrets.UpdateOAuthSecret(d.Store, userSub, oa, tok.Access, tok.Refresh, tok.ExpiresAt, tok.Scope)
		if errors.Is(uerr, secrets.ErrSecretChanged) {
			d.keepReconnected(userSub, oa.Key, out)
			continue
		}
		if uerr != nil {
			slog.Warn("surrogate: write refreshed row", "sub", userSub, "key", oa.Key, "err", uerr)
		}
		out[oa.Key] = tok.Access
	}
	if len(reconnect) > 0 {
		return fmt.Errorf("credential %s revoked — reconnect at /dash/me/connections", strings.Join(reconnect, ", "))
	}
	return nil
}

// keepReconnected puts the credential the person connected during the refresh
// in out; without one the key has no value any more.
func (d *DB) keepReconnected(userSub, key string, out map[string]string) {
	rows, err := secrets.UserOAuthSecrets(d.Store, userSub, []string{key})
	if err != nil {
		slog.Warn("surrogate: read the reconnected row", "sub", userSub, "key", key, "err", err)
		return
	}
	delete(out, key)
	for _, row := range rows {
		out[key] = row.Value
	}
}
