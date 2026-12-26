package main

// onboarding_resource.go folds onbod's /v1/onboarding REST face onto the shared
// resreg handler (resreg/README.md), retiring the five hand-rolled handlers
// (handleOnboarding{Insert,List,Approve,Deny,Reprompt}). resreg owns the
// plumbing (handler dispatch + one batch carrying the mutation AND its audit_log
// row); onbod owns the auth POLICY via the injected REST Caller + Gate — the
// same split invites_resource.go and gates_resource.go already use.
//
// The Endpoints mount at the REAL served paths from resources.OnboardingEndpoints
// — the single source the /openapi.json doc also reads, so served routes and doc
// cannot drift. No credential appears in any projection here: OnboardingRow
// omitted token_ref outright (Z3), and onbod 0006 dropped the column with its
// expiry twin once pairing left nothing writing them (BUGS F40).

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/kronael/arizuko/auth"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/resreg"
	"github.com/kronael/arizuko/resreg/resources"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/acl"
	"github.com/kronael/arizuko/store/invites"
	"github.com/kronael/arizuko/store/onboarding"
	"github.com/kronael/arizuko/store/routes"
	"github.com/kronael/arizuko/store/schema"
)

// mountOnboarding wires the /v1/onboarding REST surface onto the shared resreg
// handler with onbod's bearer-scope Caller + Gate injected.
func (a *admin) mountOnboarding(mux *http.ServeMux) {
	resreg.RegisterREST(mux, a.onboardingResource(), a.gatesRESTCaller)
}

// onboardingResource is the serving resreg.Resource for onboarding. Store is a
// store.Store over onbod.db so resreg.invoke sends the mutation+audit batch there.
// All policy lives in the injected Gate.
func (a *admin) onboardingResource() resreg.Resource {
	r := resreg.Mount(resources.OnboardingName)
	r.Handler = a.onboardingHandler
	r.Gate = a.onboardingRESTGate
	r.Store = a.st
	return r
}

// onboardingRESTGate reproduces the retired handlers' bearer-scope check
// VERBATIM: invites:write for every verb, read included (the queue page is
// operator-only, and the row set is instance-global — there is no folder to
// contain against). nil KeySet → open, mirroring admin.authed.
func (a *admin) onboardingRESTGate(x resreg.Execution, _ string, _ map[string]string) error {
	if a.ks == nil {
		return nil
	}
	if !auth.HasAnyScope(x.Caller.Scopes(), []string{"invites:write"}) {
		return resreg.Errorf(http.StatusForbidden, "missing scope invites:write")
	}
	return nil
}

// onboardingHandler runs the admission verbs against onbod.db. Unlike
// invites/gates these call the store's audited writers rather than raw tx SQL:
// ApproveOnboarding/DenyOnboarding already emit their own audit_log rows with
// the right action names, and duplicating that SQL here to save a tx would be
// the second path the repo forbids. InsertOnboarding and RepromptOnboarding are
// unaudited in the store today; that asymmetry is pre-existing, not introduced
// here.
func (a *admin) onboardingHandler(ctx context.Context, x resreg.Execution) (any, error) {
	s := a.st
	switch x.Action {
	case resreg.ActionList:
		rows, err := onboarding.ListOnboarding(s, x.Args.Str("status"))
		if err != nil {
			return nil, resreg.Errorf(http.StatusInternalServerError, "%v", err)
		}
		return map[string]any{"onboarding": rows}, nil

	case resreg.ActionCreate:
		jid := x.Args.Str("jid")
		sender := x.Args.Str("sender")
		if jid == "" || sender == "" {
			return nil, resreg.Errorf(http.StatusBadRequest, "jid and sender required")
		}
		created, err := onboarding.InsertOnboarding(s, jid, sender)
		if err != nil {
			return nil, resreg.Errorf(http.StatusInternalServerError, "%v", err)
		}
		return map[string]bool{"ok": true, "created": created}, nil

	case resreg.Action("approve"):
		jid := x.Args.Str("jid")
		if jid == "" {
			return nil, resreg.Errorf(http.StatusBadRequest, "jid required")
		}
		// ApproveOnboarding returns an error for an unknown jid — surface it as
		// 404 rather than letting a typo look like a successful admission.
		if err := onboarding.ApproveOnboarding(s, jid); err != nil {
			return nil, resreg.Errorf(http.StatusNotFound, "%v", err)
		}
		return map[string]bool{"ok": true}, nil

	case resreg.Action("reprompt"):
		jid := x.Args.Str("jid")
		if jid == "" {
			return nil, resreg.Errorf(http.StatusBadRequest, "jid required")
		}
		// The Update requires the row to exist, so its refusal is an unknown jid —
		// the same 404 the approve branch above gives, rather than a typo reading
		// as a successful re-greeting (BUGS L268).
		switch err := onboarding.RepromptOnboarding(s, jid); {
		case errors.Is(err, schema.ErrRefused):
			return nil, resreg.Errorf(http.StatusNotFound, "no chat awaiting onboarding at %q", jid)
		case err != nil:
			return nil, resreg.Errorf(http.StatusInternalServerError, "%v", err)
		}
		return map[string]bool{"ok": true}, nil

	case resreg.Action("invite"):
		jid := x.Args.Str("jid")
		glob := x.Args.Str("target_glob")
		if jid == "" || glob == "" {
			return nil, resreg.Errorf(http.StatusBadRequest, "jid and target_glob required")
		}
		expiresAt, err := parseExpiry(x.Args)
		if err != nil {
			return nil, err
		}
		inv, link, err := a.inviteWaiting(ctx, jid, glob, x.Args.Str("issued_by_sub"), expiresAt)
		if err != nil {
			return nil, err
		}
		return inviteSentJSON{InvitesRow: toInviteJSON(inv), AcceptURL: link}, nil

	case resreg.ActionDelete:
		jid := x.Args.Str("jid")
		if jid == "" {
			return nil, resreg.Errorf(http.StatusBadRequest, "jid required")
		}
		if err := onboarding.DenyOnboarding(s, jid); err != nil {
			return nil, resreg.Errorf(http.StatusInternalServerError, "%v", err)
		}
		return map[string]bool{"ok": true}, nil
	}
	return nil, resreg.Errorf(http.StatusBadRequest, "unknown action %q", x.Action)
}

// inviteSentJSON answers the invite action. The link is the only form of the
// bearer it carries.
type inviteSentJSON struct {
	resources.InvitesRow
	AcceptURL string `json:"accept_url"`
}

// inviteWaiting mints a single-use invite bound to a waiting chat and queues
// its link into that chat. The invite commits first so the link is live when it
// arrives, and it is revoked when the message cannot be queued.
func (a *admin) inviteWaiting(ctx context.Context, jid, targetGlob, issuedBy string,
	expiresAt *time.Time) (invites.Invite, string, error) {
	var none invites.Invite
	if issuedBy == "" {
		issuedBy = "onbod"
	}
	rows, err := onboarding.ListOnboarding(a.st, "")
	if err != nil {
		return none, "", resreg.Errorf(http.StatusInternalServerError, "%v", err)
	}
	i := slices.IndexFunc(rows, func(r onboarding.OnboardingRow) bool { return r.JID == jid })
	if i < 0 {
		return none, "", resreg.Errorf(http.StatusNotFound, "no chat awaiting onboarding at %q", jid)
	}
	table, err := routes.RouteTable(a.xdb)
	if err != nil {
		return none, "", resreg.Errorf(http.StatusInternalServerError, "%v", err)
	}
	if len(jidRoutes(table, jid)) > 0 {
		return none, "", resreg.Errorf(http.StatusConflict, "%s is already routed", jid)
	}
	if _, err := checkIssuer(a.xdb, issuedBy, []core.ACLRow{acl.InviteGrantRow(targetGlob)}); err != nil {
		if errors.Is(err, auth.ErrGrantRefused) {
			return none, "", resreg.Errorf(http.StatusForbidden, "%v", err)
		}
		return none, "", resreg.Errorf(http.StatusInternalServerError, "%v", err)
	}
	inv, token, err := invites.MintInvite(targetGlob, issuedBy, 1, expiresAt)
	if err != nil {
		return none, "", resreg.Errorf(http.StatusBadRequest, "%v", err)
	}
	inv.ChatJID, inv.Sender = jid, rows[i].Sender
	ws := &store.WriteSet{}
	if err := invites.InsertInviteInto(a.st, ws, inv, resreg.Errorf(http.StatusInternalServerError,
		"an invite already exists at ref %s", inv.Ref)); err != nil {
		return none, "", resreg.Errorf(http.StatusInternalServerError, "%v", err)
	}
	if err := a.st.Apply(ctx, ws); err != nil {
		return none, "", resreg.Errorf(http.StatusInternalServerError, "%v", err)
	}
	link := core.InviteURL(a.authBaseURL, token)
	if err := queueToChat(ctx, a.xdb, jid, "onboarding-invite",
		"You're invited. Open this link, sign in and accept: "+link); err != nil {
		if rerr := invites.RevokeInviteByRef(a.st, inv.Ref); rerr != nil {
			slog.Error("revoke the undelivered invite", "ref", inv.Ref, "err", rerr)
		}
		return none, "", resreg.Errorf(http.StatusBadGateway, "the message was not queued and no invite stands: %v", err)
	}
	return inv, link, nil
}
