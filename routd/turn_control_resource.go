package routd

import (
	"context"
	"net/http"
	"slices"
	"time"

	"github.com/kronael/arizuko/auth"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/resreg"
	"github.com/kronael/arizuko/resreg/resources"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/turns"
	mcpserver "github.com/mark3labs/mcp-go/server"
)

func (s *Server) turnControlResource() resreg.Resource {
	r := resreg.Mount(resources.TurnControlName)
	r.Store, r.Handler = s.db.Store, s.turnControlHandler
	return r
}

func (s *Server) mountTurnControl(mux *http.ServeMux) {
	r := s.turnControlResource()
	r.Gate = func(x resreg.Execution, _ string, _ map[string]string) error {
		verb := "read"
		if x.Action.Mutates() {
			verb = "write"
		}
		if s.verify == nil || (x.Caller.Folder == "" &&
			(s.db.IsOperator(x.Caller.Sub) || (x.Caller.Sub == "service:dashd" &&
				auth.HasScope(x.Caller.Scopes(), resources.TurnControlName, verb)))) {
			return nil
		}
		return resreg.Errorf(http.StatusForbidden, "turn control requires an operator")
	}
	resreg.RegisterREST(mux, r, s.restCaller(nil))
}

func (s *Server) turnControlPostBuild(folder, caller string, authorize authorizeFn,
	visible func(string) bool) func(*mcpserver.MCPServer) {
	r := s.turnControlResource()
	r.Gate = func(x resreg.Execution, _ string, _ map[string]string) error {
		if authorize("**", "admin", nil) &&
			authorize("**", "mcp:"+resources.TurnControlMCPNames[x.Action], nil) {
			return nil
		}
		return resreg.Errorf(http.StatusForbidden, "turn control requires an operator")
	}
	return mountAgentResource(r, caller, folder, visible)
}

func (s *Server) turnControlHandler(ctx context.Context, x resreg.Execution) (any, error) {
	control, _, err := turns.ReadTurnControl(ctx, s.db.Store)
	if err != nil {
		return nil, err
	}
	running, err := turns.RunningTurns(s.db.Store)
	if err != nil {
		return nil, err
	}
	running = slices.DeleteFunc(running, func(tc turns.TurnContext) bool { return tc.State != schema.TurnPendingRetry })
	switch x.Action {
	case resreg.ActionList:
		rows := []resources.TurnControlRow{}
		if control.Holds(control.Folder) {
			rows = append(rows, resources.TurnControlRow{Folder: control.Folder, Cause: control.Reason,
				NextAttemptAt: core.TS(control.NextProbeAt)})
		}
		for _, tc := range running {
			rows = append(rows, resources.TurnControlRow{TurnID: tc.TurnID, Folder: tc.Folder,
				ChatJID: tc.ChatJID, Cause: tc.FailureCause, RetryCount: tc.RetryCount,
				NextAttemptAt: core.TS(tc.NextAttemptAt)})
		}
		return rows, nil
	case resreg.Action("retry"):
		now := time.Now()
		if s.loop != nil {
			now = s.loop.q.Now()
		}
		var tc *turns.TurnContext
		if id := x.Args.Str("turn_id"); id != "" {
			i := slices.IndexFunc(running, func(tc turns.TurnContext) bool { return tc.TurnID == id })
			if i < 0 {
				return nil, resreg.Errorf(http.StatusConflict, "turn %s is not deferred; list turn control again", id)
			}
			tc = &running[i]
		}
		var hold *turns.TurnControlState
		if control.Phase == "open" && now.Before(control.NextProbeAt) && (tc == nil || control.Holds(tc.Folder)) {
			hold = &control
		}
		if hold == nil && tc == nil {
			return nil, resreg.Errorf(http.StatusConflict, "the breaker holds nothing for a later time")
		}
		ok, err := turns.RetryNow(ctx, s.db.Store, hold, tc, now)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, resreg.Errorf(http.StatusConflict, "turn control changed; list it again")
		}
		return map[string]bool{"ok": true}, nil
	}
	return nil, resreg.Errorf(http.StatusBadRequest, "unknown turn control action")
}
