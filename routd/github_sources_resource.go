package routd

// github_sources_resource.go is the one renderer for gitd's delivery-source
// registry (gitd/README.md): the agent's three tools and the operator REST face
// share this handler. Registering a source seeds route rows, so the REST gate
// is the routes gate; the owner_folder is ALWAYS the caller's folder and the
// arg-carried target_folder only picks where the seeded routes deliver.

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	mcpserver "github.com/mark3labs/mcp-go/server"

	"github.com/kronael/arizuko/audit"
	"github.com/kronael/arizuko/auth"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/groupfolder"
	"github.com/kronael/arizuko/resreg"
	"github.com/kronael/arizuko/resreg/resources"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/ingress"
)

const (
	githubSourcesActionRegister = resreg.Action("register")
	githubSourcesActionRevoke   = resreg.Action("revoke")
)

func (s *Server) githubSourcesResource() resreg.Resource {
	r := resreg.Mount(resources.GitHubSourcesName)
	r.Handler = s.githubSourcesHandler
	r.Store = s.db.Store
	return r
}

func (s *Server) githubSourcesHandler(ctx context.Context, x resreg.Execution) (any, error) {
	folder := x.Caller.Folder
	st := s.db.Store
	switch x.Action {
	case resreg.ActionList:
		rows, err := ingress.ListGitHubSources(st, folder)
		if err != nil {
			return nil, resreg.Errorf(http.StatusInternalServerError, "%v", err)
		}
		out := make([]resources.GitHubSourcesRow, len(rows))
		for i, r := range rows {
			out[i] = resources.GitHubSourcesRow{Source: r.Source, OwnerFolder: r.OwnerFolder,
				CreatedAt: r.CreatedAt.UTC().Format("2006-01-02T15:04:05Z07:00")}
		}
		return out, nil

	case githubSourcesActionRegister:
		if folder == "" {
			return nil, resreg.Errorf(http.StatusBadRequest, "owner_folder required")
		}
		key, err := ingress.GitHubSourceKey(strings.TrimSpace(x.Args.Str("kind")),
			strings.TrimSpace(x.Args.Str("name")))
		if err != nil {
			return nil, resreg.Errorf(http.StatusBadRequest, "%v", err)
		}
		target := strings.TrimSpace(x.Args.Str("target_folder"))
		if target == "" {
			target = folder
		}
		if !groupfolder.IsValidFolder(target) {
			return nil, resreg.Errorf(http.StatusBadRequest, "invalid target_folder %q", target)
		}
		if x.Surface == audit.SurfaceREST && !groupfolder.Contains(folder, target) {
			return nil, resreg.Errorf(http.StatusForbidden, "target_folder must equal or descend from owner_folder")
		}
		// A source already registered is the one refusal this batch can answer, and
		// it reaches the caller from the batch rather than from this call — so the
		// 409 is declared with the write.
		taken := resreg.Errorf(http.StatusConflict, "%v: %s", ingress.ErrGitHubSourceExists, key)
		secret, err := ingress.AddGitHubSourceInto(ctx, st, x.Writes, ingress.GitHubSource{Source: key, OwnerFolder: folder}, target, taken)
		if errors.Is(err, store.ErrNoSecretsKey) {
			return nil, resreg.Errorf(http.StatusInternalServerError, "%v", err)
		}
		if err != nil {
			return nil, resreg.Errorf(http.StatusBadRequest, "%v", err)
		}
		url := ""
		if base := core.PublicBaseURL(s.webHost); base != "" {
			url = base + "/github/" + key
		}
		slog.Info("register_github_source", "folder", folder, "target", target, "source", key)
		return map[string]any{"source": key, "url": url, "secret": secret}, nil

	case githubSourcesActionRevoke:
		key := strings.TrimSpace(x.Args.Str("source"))
		if _, _, err := ingress.ParseGitHubSourceKey(key); err != nil {
			return nil, resreg.Errorf(http.StatusBadRequest, "%v", err)
		}
		deleted, err := ingress.RemoveGitHubSourceInto(ctx, st, x.Writes, key, folder)
		if err != nil {
			return nil, resreg.Errorf(http.StatusInternalServerError, "%v", err)
		}
		slog.Info("revoke_github_source", "folder", folder, "source", key, "deleted", deleted)
		return map[string]any{"deleted": deleted}, nil
	}
	return nil, resreg.Errorf(http.StatusBadRequest, "unknown action %q", x.Action)
}

// mountGitHubSources wires the operator REST face. Same gate and owner
// resolution as route tokens: a source is a routed ingress credential.
func (s *Server) mountGitHubSources(mux *http.ServeMux) {
	res := s.githubSourcesResource()
	res.Gate = func(x resreg.Execution, action string, params map[string]string) error {
		if err := s.routeTokensRESTGate(x, action, params); err != nil {
			return err
		}
		if s.verify != nil && x.Action == githubSourcesActionRegister &&
			(x.Caller.Claims["jwt_folder"] != "" || !auth.HasAnyScope(x.Caller.Scopes(), []string{"routes:write"})) {
			return resreg.Errorf(http.StatusForbidden, "operator access required")
		}
		return nil
	}
	resreg.RegisterREST(mux, res, s.restCaller(routeTokensOwner))
}

// githubSourcesPostBuild mounts the tools on the agent socket. Registering is
// default-deny like issue_webhook: only a grant covering the target authorizes.
func (s *Server) githubSourcesPostBuild(folder, callerSub string, authorize authorizeFn, visible func(string) bool) func(*mcpserver.MCPServer) {
	res := s.githubSourcesResource()
	res.Gate = func(x resreg.Execution, _ string, _ map[string]string) error {
		name := resources.GitHubSourcesMCPNames[x.Action]
		target := folder
		if x.Action == githubSourcesActionRegister {
			if !authorize("**", "admin", nil) {
				return resreg.Errorf(http.StatusForbidden, "operator access required")
			}
			if t := strings.TrimSpace(x.Args.Str("target_folder")); t != "" {
				target = t
			}
		}
		if !authorize(target, "mcp:"+name, nil) {
			return resreg.Errorf(http.StatusForbidden, "%s on %s: not permitted", name, target)
		}
		return nil
	}
	return mountAgentResource(res, callerSub, folder, visible)
}
