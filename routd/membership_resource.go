package routd

// Unpair removes pairing edges after checking the authority the edge carries.

import (
	"context"
	"log/slog"
	"net/http"
	"strings"

	mcpserver "github.com/mark3labs/mcp-go/server"

	"github.com/kronael/arizuko/audit"
	"github.com/kronael/arizuko/auth"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/resreg"
	"github.com/kronael/arizuko/resreg/resources"
	"github.com/kronael/arizuko/store/onboarding"
)

// membershipResource is the single renderer for both unpair faces. contain
// receives the resolved target — the child's routing folder for the agent,
// the row's parent for REST.
func (s *Server) membershipResource(contain containFn, check grantCheck) resreg.Resource {
	r := resreg.Mount(resources.ACLMembershipName)
	r.Store = s.db.Store
	r.Handler = func(ctx context.Context, x resreg.Execution) (any, error) {
		return s.membershipHandler(ctx, x, contain, check)
	}
	return r
}

func (s *Server) membershipHandler(ctx context.Context, x resreg.Execution, contain containFn, check grantCheck) (any, error) {
	if x.Action != resreg.ActionDelete {
		return nil, resreg.Errorf(http.StatusBadRequest, "unknown action %q", x.Action)
	}
	child := strings.TrimSpace(x.Args.Str("child"))
	parent := strings.TrimSpace(x.Args.Str("parent"))
	if parent == "" || (x.Surface == audit.SurfaceREST && child == "") {
		return nil, resreg.Errorf(http.StatusBadRequest, "child and parent required")
	}
	target := parent
	if x.Surface != audit.SurfaceREST {
		// Agent face: the caller proves it handles the chat, not that it owns
		// the account — the same read the mint gate does.
		var err error
		if target, err = pairingTargetFolder(s.db,
			strings.TrimSpace(x.Args.Str("jid"))); err != nil {
			return nil, err
		}
	}
	if err := contain(x.Caller, x.Action, target); err != nil {
		return nil, err
	}
	if x.Surface != audit.SurfaceREST {
		var err error
		child, err = pairingSender(ctx, s.db,
			strings.TrimSpace(x.Args.Str("jid")),
			strings.TrimSpace(x.Args.Str("sender")))
		if err != nil {
			return nil, err
		}
	}
	v, err := check(x, auth.Mutation{Remove: true, Row: core.ACLRow{Principal: child, Scope: target}, Parent: parent})
	if err != nil {
		return nil, resreg.Errorf(http.StatusForbidden, "%v", err)
	}
	x.Writes.Prove(v)
	// added_by='pairing' is the whole scope: a role or manifest edge matches
	// zero rows. The delete conditions on the edge being pairing's, so its
	// refusal IS the not-found answer, reached from the batch.
	if err := onboarding.UnpairInto(s.db.Store, x.Writes, child, parent, resreg.Errorf(http.StatusNotFound, "no pairing between %s and %s to remove", child, parent)); err != nil {
		return nil, resreg.Errorf(http.StatusInternalServerError, "%v", err)
	}
	slog.Info("unpair", "child", child, "parent", parent, "surface", x.Surface)
	return map[string]any{"removed": true, "child": child, "parent": parent}, nil
}

// membershipPostBuild mounts `unpair` on the agent socket.
func (s *Server) membershipPostBuild(folder, callerSub string, visible func(string) bool, t turnMCP) func(*mcpserver.MCPServer) {
	contain := func(resreg.Caller, resreg.Action, string) error { return nil }
	res := s.membershipResource(contain, func(_ resreg.Execution, m auth.Mutation) (objstore.Version, error) {
		return auth.CheckGrant(s.db.Store, turnGranter(t), auth.Ask{Action: "mcp:unpair", Scope: m.Row.Scope}, m)
	})
	res.Gate = agentAllowGate
	return mountAgentResource(res, callerSub, folder, visible)
}

// mountMembership wires DELETE /v1/acl_membership onto the SAME handler; the
// contain seam is the account-side proof: the caller's verified sub must be
// the edge's parent, so a signed-in human drops only their own pairings.
func (s *Server) mountMembership(mux *http.ServeMux) {
	contain := func(c resreg.Caller, _ resreg.Action, target string) error {
		if s.verify == nil {
			return nil
		}
		// c.Sub carries the JWT "user:" prefix; the stored parent is bare (auth/README.md
		// § Files, sub.go). Comparing them raw never matches.
		if c.Sub == "" || auth.BareSub(c.Sub) != target {
			return resreg.Errorf(http.StatusForbidden,
				"only the linked account may unpair it")
		}
		return nil
	}
	res := s.membershipResource(contain, func(x resreg.Execution, m auth.Mutation) (objstore.Version, error) {
		return auth.CheckGrant(s.db.Store, auth.Caller{Principal: auth.BareSub(x.Caller.Sub)}, auth.Ask{}, m)
	})
	// No scope gate: being the edge's parent IS the authorization, and that
	// check needs the row's parent arg, so it rides contain. resreg's
	// defaultGate would demand an acl_membership:delete scope nobody holds.
	res.Gate = agentAllowGate
	resreg.RegisterREST(mux, res, s.membershipRESTCaller)
}

// membershipRESTCaller carries the verified sub; Folder stays empty because
// the REST face is bound to the account, not a folder subtree. A nil Verifier
// is open.
func (s *Server) membershipRESTCaller(r *http.Request) (resreg.Caller, error) {
	var sub string
	if s.verify != nil {
		var err error
		sub, _, _, err = s.verify.Verify(r)
		if err != nil {
			return resreg.Caller{}, err
		}
	}
	return resreg.Caller{Sub: sub}, nil
}
