package main

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/kronael/arizuko/resreg/resources"
)

func (d *dash) handleTurnControl(w http.ResponseWriter, r *http.Request) {
	if !d.requireOperator(w, r) {
		return
	}
	body, status, err := d.routdGet(r.Context(), "/v1/turn_control")
	if err != nil || status != http.StatusOK {
		http.Error(w, upstreamErr("routd", status, body), http.StatusBadGateway)
		return
	}
	var rows []resources.TurnControlRow
	if err := json.Unmarshal(body, &rows); err != nil {
		http.Error(w, "invalid turn control response", http.StatusBadGateway)
		return
	}
	pageTopFor(w, r, "waiting turns")
	_, _ = fmt.Fprint(w, `<p>A turn that cannot run now waits here with its cause and its next attempt. Its messages stay saved and it retries automatically. The breaker row holds a folder, or every folder, until its next attempt.</p>`)
	var cells [][]string
	for _, row := range rows {
		turn, folder := row.TurnID, row.Folder
		if turn == "" {
			turn = "breaker"
			if folder == "" {
				folder = "every folder"
			}
		}
		retry := fmt.Sprintf(`<form method="post" action="/dash/turn-control/retry"><input type="hidden" name="turn_id" value="%s"><button>Retry now</button></form>`, esc(row.TurnID))
		cells = append(cells, []string{esc(turn), esc(folder), esc(row.ChatJID), esc(row.Cause),
			fmt.Sprint(row.RetryCount), esc(row.NextAttemptAt), retry})
	}
	_, _ = fmt.Fprint(w, htmlTable([]string{"turn", "folder", "chat", "cause", "retries", "next attempt", "control"}, cells, "no turn is waiting"))
	pageClose(w, r)
}

func (d *dash) handleTurnControlRetry(w http.ResponseWriter, r *http.Request) {
	if !d.requireOperator(w, r) || !requireSameOrigin(w, r) {
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid form", http.StatusBadRequest)
		return
	}
	body, status, err := d.routdCall(r.Context(), http.MethodPost, "/v1/turn_control/retry",
		map[string]string{"turn_id": r.FormValue("turn_id")})
	if err != nil || status != http.StatusOK {
		http.Error(w, upstreamErr("routd", status, body), http.StatusBadGateway)
		return
	}
	http.Redirect(w, r, "/dash/turn-control/", http.StatusSeeOther)
}
