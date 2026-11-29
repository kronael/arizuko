package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/kronael/arizuko/audit"
)

// Operator-only re-pair surface (whapd/README.md § Re-pairing without the log) — dashd renders the page, proxies
// POST to whapd /v1/pair/start presenting its service:dashd ES256 token (whapd
// verifies it; HMAC retire step 5), and emits an audit_log event.

const whapdDefaultURL = "http://whapd:8080"

func (d *dash) whapdURL() string {
	if u := os.Getenv("WHAPD_URL"); u != "" {
		return strings.TrimRight(u, "/")
	}
	return whapdDefaultURL
}

type pairStatus struct {
	State     string `json:"state"`
	ExpiresAt string `json:"expires_at,omitempty"`
	Since     string `json:"since,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

type pairStartResp struct {
	Code      string `json:"code,omitempty"`
	ExpiresAt string `json:"expires_at,omitempty"`
	Error     string `json:"error,omitempty"`
}

// GET /dash/channels/whatsapp/pair — render the form + live status.
func (d *dash) handleWhatsappPair(w http.ResponseWriter, r *http.Request) {
	if !d.requireOperator(w, r) {
		return
	}
	pageTopFor(w, r, "WhatsApp re-pair",
		crumb{"/dash/", "Channels"},
		crumb{"", "WhatsApp"},
		crumb{"", "re-pair"},
	)

	st := d.fetchPairStatus()
	phone := os.Getenv("WHATSAPP_PHONE")

	_, _ = fmt.Fprintf(w, `<p class="dim">Operator-only. Re-pair binds the instance's WhatsApp account to a new linked device. <a href="/pub/arizuko/components/channels.html">channels overview</a>.</p>`)
	_, _ = fmt.Fprintf(w, `<div id="pair-status" hx-get="/dash/channels/whatsapp/pair/status" hx-trigger="every 2s">%s</div>`, renderPairStatus(st))
	if d.svc == nil {
		_, _ = fmt.Fprint(w, `<p class="dim">Pair proxy unavailable (local dev)</p>`)
	} else {
		_, _ = fmt.Fprint(w, `<p class="dim">Starting a new pairing disconnects the phone currently linked until you finish scanning the new code — the bot goes offline on WhatsApp in the meantime.</p>`)
		_, _ = fmt.Fprintf(w, `<form method="post" action="/dash/channels/whatsapp/pair/start" hx-post="/dash/channels/whatsapp/pair/start" hx-target="#pair-result" hx-swap="innerHTML">
<p><label>Phone <input type="text" name="phone" value="%s" placeholder="+420..." required size="20"></label></p>
<p><button type="submit">Start pairing</button></p>
</form>`, esc(phone))
	}
	_, _ = fmt.Fprint(w, `<div id="pair-result"></div>`)
	pageClose(w, r)
}

// GET /dash/channels/whatsapp/pair/status — the status block for the page's
// poll, JSON for every other caller.
func (d *dash) handleWhatsappPairStatus(w http.ResponseWriter, r *http.Request) {
	if !d.requireOperator(w, r) {
		return
	}
	st := d.fetchPairStatus()
	if isHtmx(r) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprint(w, renderPairStatus(st))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(st)
}

// POST /dash/channels/whatsapp/pair/start — call whapd, render code once.
func (d *dash) handleWhatsappPairStart(w http.ResponseWriter, r *http.Request) {
	sub, ok := d.requireAdmin(w, r, "**")
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", 400)
		return
	}
	phone := strings.TrimSpace(r.Form.Get("phone"))
	if phone == "" {
		http.Error(w, "phone required", 400)
		return
	}
	pr := d.fetchPairStart(r.Context(), phone)
	if pr.Error != "" || pr.Code == "" {
		msg := pr.Error
		if msg == "" {
			msg = "pair-start failed"
		}
		_, _ = fmt.Fprintf(w, `<div class="banner-err">%s</div>`, esc(msg))
		return
	}
	d.auditPairStart(sub, phone)
	_, _ = fmt.Fprintf(w, `<div class="banner-ok"><p>code: <strong class="code-xl">%s</strong> &middot; expires_at %s</p>
<ol><li>Open WhatsApp on +%s</li><li>Settings &rsaquo; Linked Devices &rsaquo; Link a Device</li><li>Tap "Link with phone number instead"</li><li>Enter the code above.</li></ol></div>`,
		esc(pr.Code), esc(pr.ExpiresAt), esc(strings.TrimPrefix(phone, "+")))
}

// fetchPairStart POSTs the phone to whapd /v1/pair/start with the service:dashd
// bearer, returning a pairStartResp. Every failure mode (token unavailable,
// transport, non-2xx, decode) is reported via .Error so the caller never
// forwards or renders a half-formed result.
func (d *dash) fetchPairStart(ctx context.Context, phone string) pairStartResp {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	raw, status, err := d.bearerCall(ctx, d.whapdURL(), http.MethodPost, "/v1/pair/start",
		map[string]string{"phone": phone})
	if err != nil {
		return pairStartResp{Error: "pair-start request failed: " + err.Error()}
	}
	var pr pairStartResp
	if err := json.Unmarshal(raw, &pr); err != nil {
		return pairStartResp{Error: fmt.Sprintf("whapd returned %d (unparseable body)", status)}
	}
	if status < 200 || status >= 300 {
		if pr.Error != "" {
			return pr
		}
		return pairStartResp{Error: fmt.Sprintf("whapd returned %d", status)}
	}
	return pr
}

func (d *dash) fetchPairStatus() pairStatus {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	raw, _, err := d.bearerCall(ctx, d.whapdURL(), http.MethodGet, "/v1/pair/status", nil)
	if err != nil {
		return pairStatus{State: "unreachable", Reason: err.Error()}
	}
	var st pairStatus
	if err := json.Unmarshal(raw, &st); err != nil {
		// The page still reads "unknown"; without this nothing tells the operator
		// apart a whapd that answered garbage from one with nothing to report.
		slog.Warn("whapd pair status will not parse", "err", err)
	}
	if st.State == "" {
		st.State = "unknown"
	}
	return st
}

// pairStateLabel maps a whapd pair state to a human label.
func pairStateLabel(state string) string {
	switch state {
	case "connected":
		return "paired"
	case "qr":
		return "awaiting QR"
	case "pair_code":
		return "awaiting pairing code"
	default:
		return "unknown"
	}
}

func renderPairStatus(st pairStatus) string {
	out := fmt.Sprintf(`<p>session: <strong>%s</strong>`, esc(pairStateLabel(st.State)))
	if st.ExpiresAt != "" {
		out += " expires_at " + esc(st.ExpiresAt)
	}
	if st.Since != "" {
		out += " since " + esc(st.Since)
	}
	out += "</p>"
	return out
}

// auditPairStart records an operator-initiated WhatsApp re-pair. It used to
// fake an audit row by INSERTing a synthetic `messages` row into the pre-split
// monolith — a write no reader ever saw once messages moved to routd.db. dashd
// has a real audit sink (audit.Init on routd.db), so the event goes there.
func (d *dash) auditPairStart(sub, phone string) {
	audit.Emit(context.Background(), audit.Event{
		Category:      audit.CategoryChannel,
		Action:        "channel.pair.start",
		Actor:         sub,
		ActorSub:      sub,
		Surface:       audit.SurfaceREST,
		Resource:      "channels/whatsapp",
		Outcome:       audit.OutcomeOK,
		ParamsSummary: map[string]any{"phone": phone},
	})
}
