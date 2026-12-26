package main

import (
	"time"

	"github.com/kronael/arizuko/auth"
	"github.com/kronael/arizuko/resreg/resources"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/invites"
)

// admin serves onbod's bearer-gated /v1/* surface: the invite + gate writers
// that dashd, the host CLI, and routd's /invite + /gate commands reach instead
// of touching onbod's tables directly (ARCHITECTURE.md owner + federation). All
// mutations go through onbod's OWN store using the same audited writers.
type admin struct {
	// st is every question this face asks of onbod's own tables, wherever they
	// live: openOwned picked the endpoint or the file before this was built.
	st *store.Store
	// xdb is routd's store: routes and the ACL an invite is checked against,
	// and the queue its link is delivered through.
	xdb         *store.Store
	authBaseURL string

	ks *auth.KeySet // authd JWKS; nil (AUTHD_URL unset, e.g. local-dev) → open, like routd's nil verifier
}

// inviteCreatedJSON is the CREATE-only shape: the read shape
// (resources.InvitesRow, which has no token field) plus the raw bearer,
// returned exactly once (mirrors route_tokens' issue verbs). The bearer never
// lives on invites.Invite (I1) — the caller that just minted it passes it in
// separately.
type inviteCreatedJSON struct {
	resources.InvitesRow
	Token string `json:"token"`
}

func toInviteJSON(inv invites.Invite) resources.InvitesRow {
	out := resources.InvitesRow{
		Ref: inv.Ref, TargetGlob: inv.TargetGlob, IssuedBySub: inv.IssuedBySub,
		IssuedAt: inv.IssuedAt.Format(time.RFC3339), MaxUses: inv.MaxUses, UsedCount: inv.UsedCount,
		Redeemers: inv.Redeemers, ChatJID: inv.ChatJID, Sender: inv.Sender,
	}
	if inv.ExpiresAt != nil {
		out.ExpiresAt = inv.ExpiresAt.Format(time.RFC3339)
	}
	return out
}
