package routd

// routes_resource.go puts the agent's routing tools on ONE resreg.Resource
// (resreg/README.md). A route's TARGET decides which group a chat's turns fire in,
// so two invariants hold EXACTLY, in the HANDLER (each needs a read the
// handler already performs), not the Gate: TARGET CONTAINMENT — a target must
// be within the caller's reach via the injected contain seam, and set ALSO
// runs routeTargetWithin per route because contain binds only the OWN
// folder; and the SELF-DEFAULT GUARD — a folder must not delete or replace
// away its own seq-0 route, or it routes its own inbound into the void. list
// is the one x.Surface branch: the agent needs the whole table, the operator
// its subtree.

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	mcpserver "github.com/mark3labs/mcp-go/server"

	"github.com/kronael/arizuko/audit"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/groupfolder"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/resreg"
	"github.com/kronael/arizuko/resreg/resources"
	"github.com/kronael/arizuko/router"
	"github.com/kronael/arizuko/store/routes"
	"github.com/kronael/arizuko/store/schema"
)

// list reuses resreg.ActionList so it stays read-only (no tx); add/set/delete
// are custom strings so Mutates() is true and each opens the mutation+audit
// batch. delete addresses a row by the numeric `id` arg, NOT a PK path.
const (
	routesActionAdd    = resreg.Action("add")
	routesActionSet    = resreg.Action("set")
	routesActionDelete = resreg.Action("delete")
)

// containFn is the per-face containment seam the shared routes/scheduled_tasks
// handlers call for one (action, target). resreg carries no auth policy of its
// own; each face closes over its own rule — the agent over auth.Authorize on
// the target, REST over ownsFolder. nil means allowed; a non-nil error is a
// resreg.Errorf the handler returns verbatim.
type containFn func(c resreg.Caller, a resreg.Action, target string) error

// routesResource is the single renderer for the four routing verbs, mounted on
// the agent socket AND the operator REST face. No RowType: args are raw JSON
// strings plus the numeric id, the exact wire names the agent sends.
func (s *Server) routesResource(contain containFn, operator func(resreg.Caller) bool) resreg.Resource {
	r := resreg.Mount(resources.RoutesName)
	r.Store = s.db.Store
	r.Handler = func(ctx context.Context, x resreg.Execution) (any, error) {
		return s.routesHandler(ctx, x, contain, operator)
	}
	return r
}

func (s *Server) routesNeedGitHubOperator(x resreg.Execution) (bool, error) {
	switch x.Action {
	case routesActionAdd:
		var route core.Route
		if err := json.Unmarshal([]byte(argJSONString(x.Args, "route")), &route); err != nil {
			return false, resreg.Errorf(http.StatusBadRequest, "invalid route json")
		}
		return router.HasGitHubIngress(route.Match), nil
	case routesActionDelete:
		id := x.Args.Int("id")
		if id == 0 {
			return false, resreg.Errorf(http.StatusBadRequest, "id required")
		}
		route, found, version, err := routes.RouteByIDVersion(s.db.Store, id)
		if err == nil && !found {
			return false, resreg.Errorf(http.StatusNotFound, "route not found: %d", id)
		}
		if errors.Is(err, routes.ErrRouteIDAmbiguous) {
			return false, resreg.Errorf(http.StatusConflict, "%v", err)
		}
		if err != nil {
			return false, resreg.Errorf(http.StatusInternalServerError, "store_error")
		}
		x.Writes.Prove(version)
		return router.HasGitHubIngress(route.Match), nil
	case routesActionSet:
		var rows []core.Route
		if err := json.Unmarshal([]byte(argJSONString(x.Args, "routes")), &rows); err != nil {
			return false, resreg.Errorf(http.StatusBadRequest, "invalid routes json: %v", err)
		}
		var existing []core.Route
		version, err := objstore.ReadConsistent(context.Background(), s.db.Obj(), schema.OwnerScope(schema.OwnerRoutd), func(context.Context) error {
			var err error
			existing, err = routes.RouteTable(s.db.Store)
			return err
		})
		if err != nil {
			return false, resreg.Errorf(http.StatusInternalServerError, "store_error")
		}
		x.Writes.Prove(version)
		for _, route := range rows {
			if router.HasGitHubIngress(route.Match) {
				return true, nil
			}
		}
		for _, route := range existing {
			if (x.Caller.Folder == "" || routeTargetWithin(route.Target, x.Caller.Folder)) && router.HasGitHubIngress(route.Match) {
				return true, nil
			}
		}
	}
	return false, nil
}

// routesHandler runs add/set/delete/list. Per-target containment is the
// injected contain seam; the self-default + routeTargetWithin invariants are
// face-agnostic and stay here.
func (s *Server) routesHandler(ctx context.Context, x resreg.Execution, contain containFn, operator func(resreg.Caller) bool) (any, error) {
	folder := x.Caller.Folder
	switch x.Action {
	case resreg.ActionList:
		rows, err := routes.RouteTable(s.db.Store)
		if err != nil {
			return nil, resreg.Errorf(http.StatusInternalServerError, "store_error")
		}
		// A folder-bound caller sees its subtree's rules only, on both faces;
		// the leak guard keys on the operator test, never on folder depth.
		// shadowed_by is computed over the full table first.
		views := router.Describe(rows)
		if !operator(x.Caller) {
			views = slices.DeleteFunc(views, func(v router.RouteView) bool {
				return !routeTargetOwned(folder, v.Target)
			})
		}
		if x.Surface != audit.SurfaceREST {
			return map[string]any{"routes": views}, nil
		}
		return views, nil

	case routesActionAdd:
		var route core.Route
		if err := json.Unmarshal([]byte(argJSONString(x.Args, "route")), &route); err != nil {
			return nil, resreg.Errorf(http.StatusBadRequest, "invalid route json")
		}
		if route.Target == "" {
			return nil, resreg.Errorf(http.StatusBadRequest, "route.target required")
		}
		if err := refuseDotDot(route.Target); err != nil {
			return nil, err
		}
		// Invariant 1: the arg-carried target must be within the caller's reach.
		if err := contain(x.Caller, routesActionAdd, route.Target); err != nil {
			return nil, err
		}
		// Invariant 1b: a folder-bound caller routes only a chat of its own.
		if !operator(x.Caller) {
			if err := s.matchOwned(folder, route.Match); err != nil {
				return nil, err
			}
		}
		// An add is idempotent (a rule already there answers with its own id),
		// so the only refusal left is a rule created between the read and the
		// batch: the 409.
		raced := resreg.Errorf(http.StatusConflict,
			"route seq=%d target=%q match=%q was created under this call; ask again for its id",
			route.Seq, route.Target, route.Match)
		rid, err := routes.PutRouteInto(ctx, s.db.Store, x.Writes, route, x.Caller.Sub, resources.RoutesMCPNames[routesActionAdd], raced)
		if errors.Is(err, routes.ErrWebJIDRouted) {
			return nil, resreg.Errorf(http.StatusBadRequest, "%v", err)
		}
		if err != nil {
			return nil, resreg.Errorf(http.StatusInternalServerError, "%v", err)
		}
		slog.Info("route added", "id", rid, "target", route.Target, "match", route.Match)
		return map[string]any{"id": rid}, nil

	case routesActionSet:
		// Invariant 1: contain binds the caller's OWN folder; the per-route loop
		// below is what confines each target.
		if err := contain(x.Caller, routesActionSet, folder); err != nil {
			return nil, err
		}
		var rows []core.Route
		if err := json.Unmarshal([]byte(argJSONString(x.Args, "routes")), &rows); err != nil {
			return nil, resreg.Errorf(http.StatusBadRequest, "invalid routes json: %v", err)
		}
		for _, r := range rows {
			if err := refuseDotDot(r.Target); err != nil {
				return nil, err
			}
		}
		// Every target must be the own folder or a descendant. Skipped for the
		// empty folder (root via REST), which replaces the whole table; the agent
		// socket folder is never empty.
		if folder != "" {
			for _, r := range rows {
				if !routeTargetWithin(r.Target, folder) {
					return nil, resreg.Errorf(http.StatusForbidden, "route target outside own folder: %s", r.Target)
				}
			}
		}
		existing, err := routes.RouteTable(s.db.Store)
		if err != nil {
			return nil, resreg.Errorf(http.StatusInternalServerError, "%v", err)
		}
		// Invariant 1b: a folder-bound caller routes only chats of its own. A
		// rule that one of the folder's rows already covers grants nothing new.
		if !operator(x.Caller) {
			for _, r := range rows {
				if !slices.ContainsFunc(existing, func(e core.Route) bool { return coversRoute(e, r) }) {
					if err := s.matchOwned(folder, r.Match); err != nil {
						return nil, err
					}
				}
			}
		}
		// Invariant 2: if the live table holds a seq-0 route at this folder, the
		// replacement must keep one.
		hadDefault := false
		for _, r := range existing {
			if isSelfDefault(r, folder) {
				hadDefault = true
				break
			}
		}
		if hadDefault {
			keepsDefault := false
			for _, r := range rows {
				if isSelfDefault(r, folder) {
					keepsDefault = true
					break
				}
			}
			if !keepsDefault {
				return nil, resreg.Errorf(http.StatusForbidden, selfDefaultRefusal, folder)
			}
		}
		if err := routes.ReplaceFolderRoutesInto(ctx, s.db.Store, x.Writes, folder, rows, x.Caller.Sub, resources.RoutesMCPNames[routesActionSet]); err != nil {
			if errors.Is(err, routes.ErrWebJIDRouted) {
				return nil, resreg.Errorf(http.StatusBadRequest, "%v", err)
			}
			return nil, resreg.Errorf(http.StatusInternalServerError, "%v", err)
		}
		slog.Info("routes set", "folder", folder, "count", len(rows))
		return map[string]any{"updated": true, "count": len(rows)}, nil

	case routesActionDelete:
		rid := x.Args.Int("id")
		if rid == 0 {
			return nil, resreg.Errorf(http.StatusBadRequest, "id required")
		}
		route, err := s.db.GetRoute(rid)
		if errors.Is(err, ErrNoRoute) {
			return nil, resreg.Errorf(http.StatusNotFound, "route not found: %d", rid)
		}
		// An ambiguous id is a CONFLICT the caller can act on, and it carries both
		// coordinates: masked as store_error it is the silence L364 was filed
		// against, and the store refuses the delete either way.
		if errors.Is(err, routes.ErrRouteIDAmbiguous) {
			return nil, resreg.Errorf(http.StatusConflict, "%v", err)
		}
		if err != nil {
			// A store error is a 500, never masked as a 404.
			return nil, resreg.Errorf(http.StatusInternalServerError, "store_error")
		}
		// Invariant 2, checked before containment.
		if isSelfDefault(route, folder) {
			return nil, resreg.Errorf(http.StatusForbidden, selfDefaultRefusal, folder)
		}
		// Invariant 1: the target is resolved from the id, then bound via contain.
		if err := contain(x.Caller, routesActionDelete, route.Target); err != nil {
			return nil, err
		}
		notFound := resreg.Errorf(http.StatusNotFound, "route not found: %d", rid)
		gone, err := routes.DeleteRouteInto(ctx, s.db.Store, x.Writes, rid, notFound)
		if err != nil {
			return nil, resreg.Errorf(http.StatusInternalServerError, "%v", err)
		}
		if !gone {
			return nil, notFound
		}
		slog.Info("route deleted", "id", rid)
		return map[string]any{"deleted": true, "id": rid}, nil
	}
	return nil, resreg.Errorf(http.StatusBadRequest, "unknown action %q", x.Action)
}

// routesPostBuild mounts the routing tools on the agent socket.
func (s *Server) routesPostBuild(folder, callerSub string, authorize authorizeFn, visible func(string) bool) func(*mcpserver.MCPServer) {
	// One evaluator on the resolved target: the caller must hold mcp:<name>
	// scoped to cover it; /root elevates via authorize's allow-all.
	contain := func(_ resreg.Caller, a resreg.Action, target string) error {
		name := resources.RoutesMCPNames[a]
		target = core.ParseRouteTarget(target).Folder
		if !authorize(target, "mcp:"+name, nil) {
			return resreg.Errorf(http.StatusForbidden, "%s on %s: not permitted", name, target)
		}
		return nil
	}
	res := s.routesResource(contain, func(resreg.Caller) bool { return authorize("**", "admin", nil) })
	res.Gate = func(x resreg.Execution, _ string, _ map[string]string) error {
		needed, err := s.routesNeedGitHubOperator(x)
		if err != nil {
			return err
		}
		if needed && !authorize("**", "admin", nil) {
			return resreg.Errorf(http.StatusForbidden, "operator access required")
		}
		return nil
	}
	return mountAgentResource(res, callerSub, folder, visible)
}

// argJSONString reads a route/routes arg that arrives as a JSON string (MCP)
// or a decoded object/array (REST), so one json.Unmarshal in the handler
// serves both faces. A missing/other-typed arg yields "".
func argJSONString(args resreg.Args, key string) string {
	switch v := args[key].(type) {
	case string:
		return v
	case []any, map[string]any:
		b, err := json.Marshal(v)
		if err != nil {
			return ""
		}
		return string(b)
	}
	return ""
}

// The three writes live in store, on resreg.invoke's write set: a rule's
// coordinate is (seq, target, match) with `seq` padded so text order IS
// precedence order, and its `id` is minted from a counter store owns — two
// concurrent adds reading a maximum would hand one handle to two rules.
// added_by/added_via carry the same (who, act) pair onbod stamps (onbod/README.md):
// a reader must not need to know which daemon wrote a rule to learn who did.

// refuseDotDot keeps a path step out of a stored target: containment is a
// prefix test, which puts `a/../b` inside `a`.
func refuseDotDot(target string) error {
	if strings.Contains(core.ParseRouteTarget(target).Folder, "..") {
		return resreg.Errorf(http.StatusBadRequest, "invalid route target %q: a folder holds no \"..\"", target)
	}
	return nil
}

func routeTargetWithin(target, owner string) bool {
	folder := core.ParseRouteTarget(target).Folder
	return folder != "" && groupfolder.Contains(owner, folder)
}

const selfDefaultRefusal = "cannot delete own default route; to change its mode, " +
	"set_routes with a seq-0 row for this folder, such as target %s?observe"

// isSelfDefault reports whether r is a folder's seq-0 default route — the one
// a group cannot delete without orphaning its own inbound traffic. The mode is
// the folder's to choose: an observed default still stores every message.
func isSelfDefault(r core.Route, owner string) bool {
	return r.Seq == 0 && core.ParseRouteTarget(r.Target).Folder == owner
}

// coversRoute reports whether every message r takes already goes to held's
// folder: held is for the same folder at the same seq or before it, and r repeats
// each of its predicates. set_routes mints r a new id, so r stands after every
// row its seq already has.
func coversRoute(held, r core.Route) bool {
	if core.ParseRouteTarget(held.Target).Folder != core.ParseRouteTarget(r.Target).Folder || held.Seq > r.Seq {
		return false
	}
	predicates := strings.Fields(r.Match)
	for p := range strings.FieldsSeq(held.Match) {
		if !slices.Contains(predicates, p) {
			return false
		}
	}
	return true
}
