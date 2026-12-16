package main

import (
	"context"
	"log/slog"
	"net/http"
	"strings"

	"github.com/kronael/arizuko/auth"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/groupfolder"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/router"
	"github.com/kronael/arizuko/store/routes"
	"github.com/kronael/arizuko/store/schema"
)

func (d *dash) callerScope(r *http.Request) (auth.Policy, bool) {
	if p, ok := r.Context().Value(policyCtxKey{}).(auth.Policy); ok {
		return p, p.IsOperator()
	}
	if reviewerSub(r) == "" {
		return auth.Policy{}, false
	}
	p, _, err := auth.ReadPolicy(d.routdStore(), auth.Caller{Principal: reviewerSub(r)})
	if err != nil {
		slog.Error("dashd: caller policy read failed", "err", err)
		return auth.Policy{}, false
	}
	return p, p.IsOperator()
}

func visible(p auth.Policy, folder string) bool {
	return folder != "" && p.Allows("interact", folder, nil)
}

func (d *dash) requireVisible(w http.ResponseWriter, r *http.Request, folder string) bool {
	if _, ok := requireUser(w, r); !ok {
		return false
	}
	p, _ := d.callerScope(r)
	if !visible(p, folder) {
		auth.Forbidden(w, "dashd", "You do not have access to "+folder+".")
		return false
	}
	return true
}

func (d *dash) requireOperator(w http.ResponseWriter, r *http.Request) bool {
	if _, ok := requireUser(w, r); !ok {
		return false
	}
	if _, operator := d.callerScope(r); !operator {
		auth.Forbidden(w, "dashd", "Operator access required.")
		return false
	}
	return true
}

// jidFolder maps a message chat_jid to its routing-target folder for visibility
// filtering. A web:/hook: JID resolves through the folder its mint RECORDED, because
// the JID grammar reads `hook:a/b/c` as folder `a/b` and would show tenant `a`'s
// message to tenant `a/b` (BUGS L4); the grammar stays the fallback for a token minted
// before the column. Empty when no folder can be determined — such a message is
// invisible to every non-operator.
func (d *dash) jidFolder(jid string) string {
	if strings.HasPrefix(jid, "web:") || strings.HasPrefix(jid, "hook:") {
		target, err := routes.RouteTokenTargetByJID(
			context.Background(), d.routd, jid)
		if err != nil {

			slog.Error("route token target read failed; message stays invisible",
				"jid", jid, "err", err)
			return ""
		}
		if target != "" {
			return target
		}
		return groupfolder.JidFolder(jid)
	}
	var table []core.Route
	_, err := objstore.ReadConsistent(context.Background(), d.routd,
		schema.OwnerScope(schema.OwnerRoutd), func(context.Context) error {
			var err error
			table, err = routes.RouteTable(d.routdStore())
			return err
		})
	if err != nil {
		slog.Error("read dashboard routes", "err", err)
		return ""
	}
	return core.ParseRouteTarget(router.ResolveRoute(core.Message{ChatJID: jid, Verb: "message"}, table)).Folder
}

func (d *dash) countVisible(name string, p auth.Policy,
	each func() ([]string, error), toFolder func(string) string) int {
	vals, err := each()
	if err != nil {
		slog.Warn("scope: list", "count", name, "err", err)
	}
	n := 0
	for _, v := range vals {
		if visible(p, toFolder(v)) {
			n++
		}
	}
	return n
}

func folderIdentity(f string) string { return f }

func (d *dash) countVisibleGroups(p auth.Policy) int {
	st := d.ds()
	return d.countVisible("groups", p, st.GroupFolders, folderIdentity)
}

func (d *dash) countVisibleErroredChats(p auth.Policy) int {
	st := d.ds()
	return d.countVisible("errored-chats", p, st.ErroredChatJIDs, d.jidFolder)
}

func (d *dash) countVisibleFailedTasks(p auth.Policy) int {
	st := d.ds()
	return d.countVisible("failed-tasks", p, st.FailedTaskOwners, folderIdentity)
}

func reviewerSub(r *http.Request) string {
	return strings.TrimPrefix(strings.TrimSpace(r.Header.Get("X-User-Sub")), "user:")
}

func (d *dash) adminOn(r *http.Request, scope string) bool {
	caller := auth.Caller{Principal: reviewerSub(r)}
	if scope == "**" {
		return auth.IsOperatorSub(d.routdStore(), caller.Principal)
	}
	return auth.Authorize(d.routdStore(), caller, "admin", scope, nil)
}

func (d *dash) requireWriter(w http.ResponseWriter, r *http.Request) (string, bool) {
	sub, ok := requireUser(w, r)
	if !ok {
		return "", false
	}
	if !requireSameOrigin(w, r) {
		return "", false
	}
	return strings.TrimPrefix(sub, "user:"), true
}

func (d *dash) requireAdmin(w http.ResponseWriter, r *http.Request, scope string) (string, bool) {
	sub, ok := d.requireWriter(w, r)
	if !ok {
		return "", false
	}
	if !d.adminOn(r, scope) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return "", false
	}
	return strings.TrimPrefix(sub, "user:"), true
}

// requireUser returns the verified caller sub from X-User-Sub (set by
// proxyd's signed-identity middleware). Empty → 401, write a banner body.
func requireUser(w http.ResponseWriter, r *http.Request) (string, bool) {
	sub := strings.TrimSpace(r.Header.Get("X-User-Sub"))
	if sub == "" {
		http.Error(w, "unauthenticated", http.StatusUnauthorized)
		return "", false
	}
	return sub, true
}

// requireSameOrigin is the CSRF guard for state-changing requests. The dash
// is fronted by proxyd; the browser's Origin must name auth.PublicHost. A missing Origin (curl, server-to-server)
// is allowed because the signed X-User-Sub already proves identity; a wrong
// Origin is rejected.
func requireSameOrigin(w http.ResponseWriter, r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	host := auth.PublicHost(r)
	// Strip scheme from Origin to compare with Host header (host:port).
	if i := strings.Index(origin, "://"); i >= 0 {
		origin = origin[i+3:]
	}
	if origin != host {
		http.Error(w, "csrf: cross-origin write rejected", http.StatusForbidden)
		return false
	}
	return true
}
