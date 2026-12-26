package main

import (
	"errors"
	"fmt"
	"html"
	"html/template"
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	"github.com/kronael/arizuko/auth"
	"github.com/kronael/arizuko/resreg"
	"github.com/kronael/arizuko/store/onboarding"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/theme"
)

// handleDash renders the operator admission-queue page: every onboarding row
// with approve/deny/reprompt action forms. Reads onbod's OWNED onboarding
// table directly (a.st); the action forms POST to the dash mutation
// shims (handleDashApprove/Deny/Reprompt), which call the SAME store writers
// the /v1 handlers use — one writer per resource, no parallel path. There is
// nothing credential-shaped left to render: onbod 0006 dropped the last
// token column, so the table holds admission facts and nothing else.
func (a *admin) handleDash(w http.ResponseWriter, r *http.Request) {
	if !auth.RequireOperator(w, r, a.ks, "onbod") {
		return
	}
	rows, err := onboarding.ListOnboarding(a.st, "")
	if err != nil {
		slog.Error("dash: list onboarding", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	gates, err := loadGates(a.st)
	if err != nil {
		slog.Error("dash: load gates", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	var b strings.Builder
	b.WriteString(theme.Crumb("onbod") + `<h1>onbod</h1><p><a href="/dash/settings/onbod/">Settings</a></p>`)
	if len(gates) == 0 {
		b.WriteString(`<p>No gate is configured, so nobody waits for approval and an approval creates no world. ` +
			`Send the chat a link with <strong>send invite</strong> on its row, or add a gate with <code>/gate add</code>.</p>`)
	}
	if len(rows) == 0 {
		b.WriteString(`<p class="empty">Nobody is waiting for approval.</p>`)
	} else {
		b.WriteString(`<table><thead><tr><th>JID</th><th>Status</th><th>Gate</th><th>Created</th><th></th></tr></thead><tbody>`)
		for _, row := range rows {
			fmt.Fprintf(&b,
				`<tr><td>%s</td><td>%s</td><td>%s</td><td class="dim">%s</td><td>%s</td></tr>`,
				esc(row.JID), esc(row.Status), esc(theme.OrDash(row.Gate)),
				theme.AbbrTS(row.Created), actionForms(row.JID, len(gates) > 0 && row.Status != schema.StatusApproved))
		}
		b.WriteString(`</tbody></table>`)
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = fmt.Fprint(w, theme.Shell(r, "Onboarding queue", "/dash/services/", true, template.HTML(b.String())))
}

// actionForms renders the invite form and the approve/deny/reprompt buttons for one row; approve only
// where an approval changes something. Each is a
// same-origin POST to a dash mutation shim. Deny is .btn-danger (drops the row;
// the JID restarts onboarding on its next message). All HTML form POSTs — no JS.
//
// Reprompt is the operator's BYPASS of the greeting cooldown, not the only way
// to re-greet: a chat that messages again past onboarding.PairingTTL gets a fresh
// link on its own (onbod/README.md). It resets the row completely, admission verdict
// included, so this row goes back to the start of the queue.
func actionForms(jid string, canApprove bool) string {
	e := esc(url.PathEscape(jid))
	approve := ""
	if canApprove {
		approve = fmt.Sprintf(`<form class="form-inline" method="POST" action="/dash/onbod/approve/%s"><button type="submit">approve</button></form> `, e)
	}
	invite := fmt.Sprintf(
		`<form class="form-inline" method="POST" action="/dash/onbod/invite/%s">`+
			`<input name="target_glob" value="/" size="10" required aria-label="invite target" `+
			`title="a folder to join, parent/ to create under, / for a new world"> `+
			`<button type="submit">send invite</button></form> `, e)
	return invite + approve + fmt.Sprintf(
		`<form class="form-inline" method="POST" action="/dash/onbod/deny/%s"><button type="submit" class="btn-danger">deny</button></form> `+
			`<form class="form-inline" method="POST" action="/dash/onbod/reprompt/%s"><button type="submit" class="btn-secondary">reprompt</button></form>`,
		e, e)
}

// handleDashApprove/Deny/Reprompt are the dash mutation shims: they call the SAME
// store writers the /v1 handlers use, then redirect back to the queue. The store
// method is the single writer per resource (root CLAUDE.md § "One renderer, many
// sinks") — these and the /v1 handlers share it.
//
// The gate is RequireWrite, not RequireOperator. All three are browser POSTs
// authenticated by the operator's cookie, so without the same-origin half a
// third-party page can drive that browser into admitting a group — and admission is
// the one onbod decision nobody can take back by reading a log. authd, proxyd, routd
// and runed have always used RequireWrite for their dashboard writes; onbod was the
// daemon that read the scope and skipped the origin (BUGS `L403`).
func (a *admin) handleDashApprove(w http.ResponseWriter, r *http.Request) {
	a.dashAction(w, r, "approve", func(jid string) error { return onboarding.ApproveOnboarding(a.st, jid) })
}

func (a *admin) handleDashDeny(w http.ResponseWriter, r *http.Request) {
	a.dashAction(w, r, "deny", func(jid string) error { return onboarding.DenyOnboarding(a.st, jid) })
}

func (a *admin) handleDashReprompt(w http.ResponseWriter, r *http.Request) {
	a.dashAction(w, r, "reprompt", func(jid string) error { return onboarding.RepromptOnboarding(a.st, jid) })
}

// handleDashInvite sends the row's chat an invite under the operator's own
// authority, the writer the /v1 invite action uses.
func (a *admin) handleDashInvite(w http.ResponseWriter, r *http.Request) {
	if !auth.RequireWrite(w, r, a.ks, "onbod") {
		return
	}
	jid := r.PathValue("jid")
	_, _, err := a.inviteWaiting(r.Context(), jid, strings.TrimSpace(r.FormValue("target_glob")),
		auth.BareSub(r.Header.Get("X-User-Sub")), nil)
	if err != nil {
		slog.Error("dash: invite", "jid", jid, "err", err)
		status := http.StatusInternalServerError
		var he *resreg.HandlerError
		if errors.As(err, &he) {
			status = he.Code
		}
		http.Error(w, err.Error(), status)
		return
	}
	http.Redirect(w, r, "/dash/onbod/", http.StatusSeeOther)
}

func (a *admin) dashAction(w http.ResponseWriter, r *http.Request, action string, write func(jid string) error) {
	if !auth.RequireWrite(w, r, a.ks, "onbod") {
		return
	}
	if err := write(r.PathValue("jid")); err != nil {
		slog.Error("dash: "+action, "jid", r.PathValue("jid"), "err", err)
		http.Error(w, action+" failed", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/dash/onbod/", http.StatusSeeOther)
}

func esc(s string) string { return html.EscapeString(s) }
