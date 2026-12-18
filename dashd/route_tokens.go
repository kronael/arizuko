package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"github.com/kronael/arizuko/ipc"
	"github.com/kronael/arizuko/store/routes"
	"github.com/kronael/arizuko/theme"
)

func (d *dash) handleTokensFolder(w http.ResponseWriter, r *http.Request) {
	folder := r.PathValue("folder")
	if !d.requireVisible(w, r, folder) {
		return
	}
	pageTopFor(w, r, "Tokens — "+folder)

	tokens, err := d.listRouteTokens(r.Context(), folder)
	if err != nil {
		slog.Warn("tokens page: list", "folder", folder, "err", err)
		_, _ = fmt.Fprint(w, htmlBanner("err", "could not reach routd for token data"))
		pageClose(w, r)
		return
	}
	var tableRows [][]string
	for _, t := range tokens {
		kind := routes.RouteTokenJIDKind(t.JID)
		revoke := fmt.Sprintf(
			`<form method="post" action="/dash/tokens/%s/%s/revoke">`+
				`<button class="btn btn-danger btn-sm" type="submit">revoke</button></form>`,
			folderPath(folder), esc(url.PathEscape(t.JID)))
		tableRows = append(tableRows, []string{
			fmt.Sprintf(`<code>%s</code>`, esc(t.JID)),
			esc(kind),
			theme.AbbrTS(t.CreatedAt.UTC().Format(time.RFC3339)),
			esc(t.Context),
			revoke,
		})
	}
	_, _ = fmt.Fprint(w, htmlTable([]string{"JID", "Kind", "Created", "Context", ""}, tableRows,
		"No tokens for this group."))

	_, _ = fmt.Fprint(w, htmlSection("Issuing a token",
		`<p class="dim">Tokens are minted where they are owned, not here. `+
			`Ask the agent for a chat link or a webhook, `+
			`POST <code>/v1/route_tokens/chat</code> or <code>/v1/route_tokens/hook</code>, `+
			`or run <code>arizuko token</code>. This page lists and revokes.</p>`))

	pageClose(w, r)
}

func (d *dash) handleTokensRevoke(w http.ResponseWriter, r *http.Request) {
	folder := r.PathValue("folder")

	jid := r.PathValue("jid")

	sub, ok := d.requireAdmin(w, r, folder)
	if !ok {
		return
	}
	hit, err := routes.RevokeRouteToken(d.routdStore().AsUser(sub), jid, folder)
	if err != nil || !hit {
		http.Error(w, "revoke failed", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/dash/tokens/"+folderPath(folder)+"/", http.StatusSeeOther)
}

func (d *dash) listRouteTokens(ctx context.Context, folder string) ([]ipc.RouteTokenInfo, error) {
	var out struct {
		Tokens []ipc.RouteTokenInfo `json:"tokens"`
	}
	err := d.readRoutd(ctx, "/v1/route_tokens?owner_folder="+url.QueryEscape(folder), &out)
	return out.Tokens, err
}
