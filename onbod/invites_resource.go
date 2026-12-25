package main

// invites_resource.go folds onbod's /v1/invites REST face onto the shared resreg
// handler (resreg/README.md), retiring the three hand-rolled invite handlers
// (handleInvite{Create,List,Revoke}). resreg owns the plumbing (handler dispatch
// + one batch carrying the mutation AND its audit_log row); onbod owns the auth
// POLICY via the injected REST Caller + Gate. onbod has no agent socket, so this
// is REST-only — there is no MCP twin to share the handler with.
//
// The Endpoints mount at the REAL served paths (/v1/invites, /v1/invites/{ref})
// from resources.InvitesEndpoints — the single source the /openapi.json doc also
// reads, so served routes and doc cannot drift.

import (
	"context"
	"net/http"
	"time"

	"github.com/kronael/arizuko/resreg"
	"github.com/kronael/arizuko/resreg/resources"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/invites"
)

// mountInvites wires the /v1/invites REST surface (create/list/revoke) onto the
// shared resreg handler with onbod's bearer-scope Caller + Gate injected.
func (a *admin) mountInvites(mux *http.ServeMux) {
	resreg.RegisterREST(mux, a.invitesResource(), a.gatesRESTCaller)
}

// invitesResource is the serving resreg.Resource for invites. Endpoints come
// from resreg/resources (the same list the OpenAPI doc reads). Store is a
// store.Store over onbod.db so resreg.invoke sends the mutation+audit batch there.
// All policy lives in the injected Gate.
func (a *admin) invitesResource() resreg.Resource {
	r := resreg.Mount(resources.InvitesName)
	r.Handler = a.invitesHandler
	r.Gate = a.readWriteGate("invites")
	r.Store = a.st
	return r
}

// invitesHandler runs create/list/revoke against onbod.db. The mutating verbs
// BUFFER their write on resreg's set (x.Writes) via the store's *Into methods —
// NOT its audited ones — so the mutation and its single audit_log row ride
// resreg.invoke's one batch (calling invites.CreateInvite/RevokeInviteByRef here
// would send a batch of its own and double-audit). list is read-only and buffers
// nothing.
func (a *admin) invitesHandler(ctx context.Context, x resreg.Execution) (any, error) {
	st := a.st
	switch x.Action {
	case resreg.ActionList:
		invs, err := invites.ListInvites(st, x.Args.Str("issued_by"))
		if err != nil {
			return nil, resreg.Errorf(http.StatusInternalServerError, "%v", err)
		}
		out := make([]resources.InvitesRow, len(invs))
		for i, inv := range invs {
			out[i] = toInviteJSON(inv)
		}
		return map[string]any{"invites": out}, nil

	case resreg.ActionCreate:
		inv, rawToken, err := bufferInvite(st, x.Writes, x.Args)
		if err != nil {
			return nil, err
		}
		return inviteCreatedJSON{InvitesRow: toInviteJSON(inv), Token: rawToken}, nil

	case resreg.ActionDelete:
		ref := x.Args.Str("ref")
		if ref == "" {
			return nil, resreg.Errorf(http.StatusBadRequest, "ref required")
		}
		// ref IS the coordinate (I1) — a direct delete, no resolve step. The
		// delete conditions on the invite being there, and that refusal is the
		// only "no such ref" this surface gets — it reaches the caller from the
		// batch, which is why the 404 is declared here rather than tested for.
		if err := invites.RevokeInviteByRefInto(st, x.Writes, ref, resreg.Errorf(http.StatusNotFound, "no invite with ref %q", ref)); err != nil {
			return nil, resreg.Errorf(http.StatusInternalServerError, "%v", err)
		}
		return map[string]bool{"ok": true}, nil
	}
	return nil, resreg.Errorf(http.StatusBadRequest, "unknown action %q", x.Action)
}

func parseExpiry(args resreg.Args) (*time.Time, error) {
	s := args.Str("expires_at")
	if s == "" {
		return nil, nil
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return nil, resreg.Errorf(http.StatusBadRequest, "expires_at: %v", err)
	}
	return &t, nil
}

// bufferInvite mints an invite onto resreg's write set. The mint's RULES are
// invites.MintInvite's — target_glob required and folder-validated (trailing
// slash = subworld-create mode, which skips folder validation), max_uses
// floored at 1, the token server-generated and only its hash persisted (I1) —
// so this face and the CLI's cannot disagree about what a valid invite is.
//
// What stays here is the HTTP shape: the two arguments the wire carries but the
// mint does not take (issued_by_sub defaulting to "onbod", an RFC3339
// expires_at) and the status codes. A rejected mint is the caller's fault, so
// it is a 400 — the same answer the validation this delegates to used to give
// inline.
func bufferInvite(st *store.Store, ws *store.WriteSet,
	args resreg.Args) (invites.Invite, string, error) {
	issuedBySub := args.Str("issued_by_sub")
	if issuedBySub == "" {
		issuedBySub = "onbod"
	}
	expiresAt, err := parseExpiry(args)
	if err != nil {
		return invites.Invite{}, "", err
	}
	inv, token, err := invites.MintInvite(args.Str("target_glob"), issuedBySub,
		int(args.Int("max_uses")), expiresAt)
	if err != nil {
		return invites.Invite{}, "", resreg.Errorf(http.StatusBadRequest, "%v", err)
	}
	// A ref is 256 bits of hash, so a refused create is not a race to absorb: it
	// means two callers minted the same bearer, and the batch refusing is what
	// stops the second one revoking the first one's live invite.
	if err := invites.InsertInviteInto(st, ws, inv, resreg.Errorf(http.StatusInternalServerError,
		"an invite already exists at ref %s", inv.Ref)); err != nil {
		return invites.Invite{}, "", resreg.Errorf(http.StatusInternalServerError, "%v", err)
	}
	return inv, token, nil
}
